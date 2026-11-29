# ADR-004: Pure-Go Media Pipeline, Zero-Friction Capture, and Subprocess-Isolated ONNX Memory Engineering

- **Status**: Accepted
- **Date**: 2026-11-29
- **Decision Makers**: RecallVault Core Engineering

## Context

RecallVault's two hardest engineering bottlenecks on a **2C4G self-hosted host** are media processing in Go and multimodal neural inference in Python:

1. **Go Media & Cross-Platform Capture**: Generating 480px masonry thumbnails and distributing a desktop screenshot watcher (`recall-agent`) across macOS (`arm64`), Linux (`amd64`), and Windows (`amd64`) break down if Go links native C/C++ vision libraries (`libvips`, `libwebp`) via CGo—requiring cross-compilers, dynamic libc dependencies, and larger attack surfaces. Conversely, pure-WASM WebP encoders add heavy runtime latency and memory overhead per image.
2. **Python ONNX Memory Ceiling**: Running three neural models simultaneously—RapidOCR (ZH+EN), `multilingual-e5-small` (384-dim), and `SigLIP 2` vision + text (`onnx-community/siglip2-base-patch16-224-ONNX`, 768-dim)—inside a **`1536 MiB`** container limit caused naive ONNX Runtime + HuggingFace `tokenizers` execution to spike to **`1572.4 MB` RSS** (OOM-killed under 8x concurrent `2560x1440` screenshots), and Linux `glibc` malloc arenas refused to return freed pages after idle model unload.

## Decision

### 1. Pure-Go (`CGO_ENABLED=0`) JPEG Thumbnail Pool

In `services/go-core/internal/ingest/thumbnail.go`, we explicitly reject both CGo `libwebp`/`libvips` and WASM WebP encoders in favor of **100% pure Go**:

- Decodes PNG, JPEG, GIF (stdlib), and WebP (`golang.org/x/image/webp`, decode-only, `CGO_ENABLED=0`).
- Resizes proportionally to `480px` width via `golang.org/x/image/draw.BiLinear.Scale` and encodes compact **JPEG quality 82** (`25–40 KB` typical).
- Bounds concurrent decode/resize work with a semaphore (`THUMB_WORKERS=4`) and recycles both the `480x480x4` destination RGBA backing slices (`pixPool`) and JPEG output `bytes.Buffer` instances (`bufPool`) via `sync.Pool`.
- Resizes analysis copies to `max(w, h) <= 1600px` JPEG (~`120 KB`) before `AnalyzeBatch` gRPC transport (`MaxRecvMsgSize = 32 MiB`).

### 2. Static `recall-agent` Distribution & Minimal-Privilege MV3 DOM Capture

- **`recall-agent` (`services/go-core/cmd/recall-agent`)**: Cross-compiled with `CGO_ENABLED=0 -trimpath -ldflags="-s -w"` for Linux, macOS Apple Silicon, and Windows. Watches local screenshot directories via `fsnotify` (ignoring dotfiles and `.tmp`/`.part`/`.crdownload`), applies a `500 ms` write-burst debounce plus secondary file-size/mtime stability verification, streams SHA-256 (`StreamSHA256`, zero `os.ReadFile`) to `/direct/v1/ingest/check-hash` for 0-byte dedup, and streams novel files via `io.Pipe` authenticated with `0600`-protected `rv_pat_` tokens.
- **Manifest V3 Browser Extension (`apps/extension`)**: Declares minimal permissions (`["activeTab", "scripting", "storage"]`, `optional_host_permissions: ["http://*/*", "https://*/*"]`, zero `<all_urls>` at install) and captures the already-rendered authenticated DOM (`Alt+S`) behind login walls, stripping `<script>`/`<style>`/`<iframe>`/inline handlers with a hard `<= 2 MiB` payload cap. Go skips outbound origin fetches completely when `html_snapshot` is provided.

### 3. Four-Layer ONNX Runtime CPU Memory Engineering (`services/py-intel`)

We enforce four concrete memory controls inside `services/py-intel/`:

1. **Native C++ `sentencepiece` Binary Models Over HuggingFace `tokenizer.json`**: Replaced Rust `tokenizers` JSON loading (`50 MB` disk, `559 MB` peak / `362 MB` resident RAM across E5 + SigLIP 2's 250k-token vocabularies) with native `sentencepiece` `.model` files (`9.3 MB` disk, **`83.7 MB` RAM**), implementing exact XLM-RoBERTa/Fairseq ID shifting (`_encode_xlmr_ids`) verified to **100% bit-for-bit token ID parity**.
2. **Disable ONNX Runtime CPU Arenas & Weight Prepacking + Thread & Batch Caps**:
   - `enable_cpu_mem_arena = False`, `enable_mem_pattern = False`, `enable_mem_reuse = True`, `session.disable_prepacking = 1`, `session.set_denormal_as_zero = 1`, followed by `ctypes.CDLL("libc.so.6").malloc_trim(0)`.
   - Explicitly pins `RapidOCR(intra_op_num_threads=2, inter_op_num_threads=1)` (fixing RapidOCR's default `-1` thread explosion) and caps OCR input longest edge at `1600px`.
   - Runtime guardrail forbids `vision_model_int8.onnx` (incompatible with CPU EP `ConvInteger`), enforcing `vision_model_quantized.onnx`.
   - Splits dynamic micro-batching (`app/batcher.py`) into `TEXT_MAX_BATCH=16` and `VISION_MAX_BATCH=4` (`15 ms` coalescing window).
3. **Subprocess Isolation (`spawn`) & Instant `os._exit(0)` Idle Reclamation**:
   - All ONNX sessions live exclusively inside an isolated worker child process launched via `multiprocessing.get_context("spawn")` (never `fork`).
   - After `IDLE_UNLOAD_SECONDS=600` (10 minutes), the parent reaper terminates the worker via `os._exit(0)`, returning 100% of physical RSS pages to the Linux kernel in **`< 5 ms`**—bypassing both `glibc` malloc arena retention and 1–2 s C++ ORT teardown races. On crash or `SIGKILL`, the gRPC server survives and transparently respawns a fresh worker on the next RPC.
4. **Docker OverlayFS Image Hygiene (`services/py-intel/Dockerfile`)**:
   - Multi-stage `python:3.12-slim` + `uv` build excluding GUI `opencv-python` in favor of `opencv-python-headless` (`-75.6 MiB`), stripping `.so` debug symbols and `__pycache__`, zero PyTorch, zero baked model weights, and keeping `/app/.venv` root-owned read-only so `chown -R` never triggers an OverlayFS copy-up layer duplication.

## Empirical Evidence

All measurements captured directly from live runs in this repository (`benchmarks/pprof/`, `benchmarks/onnx/spike_baseline.json`, `PROGRESS.md`):

### Pure-Go Media & Static Capture

- **Live `pprof` Profiling Under Concurrent Uploads (`benchmarks/pprof/`, 10 workers, 2,230 unique `1280x720` PNGs in `22.08 s`, `100.98 QPS`, `0` errors)**:
  - Upload + thumbnail latency: **P50 `98.45 ms`**, **P95 `121.55 ms`**, **P99 `132.31 ms`**.
  - CPU hot path (`cpu_top.txt`, `64.66 s` across 4 workers): `BiLinear` scaling (`40.56%` flat combined `scaleX_RGBA` + `scaleY_RGBA_Src`), PNG decode (`36.05%` cum), JPEG encode (`6.12%` cum); **GC scanning only `0.76%` cum**.
  - Heap & `sync.Pool` proof (`heap_alloc_space_top.txt`, `heap_inuse_space_top.txt`, `heap_post_drain_inuse_top.txt`): `ThumbnailPool` pooled allocations accounted for only `4.32%` of total `alloc_space` (`bufPool` did not even appear in the top 25 allocators); peak live `inuse_space` stayed capped at **`51.55 MB`** under full 10-way saturation and drained cleanly to **`6.18 MB`** after GC.
  - Zero goroutine leaks (`goroutine_drained.txt`): after 2,230 concurrent uploads drained, runtime settled back to exactly **`18` goroutines**.
- **Pure-Static `recall-agent` Binaries (`make build-agent`)**:
  - `recall-agent-darwin-arm64`: **`6.3 MB`** | `recall-agent-linux-amd64`: **`6.7 MB`** | `recall-agent-windows-amd64.exe`: **`6.9 MB`** (all `< 10 MB`, zero libc dependency).

### Python 2C4G ONNX Memory Engineering

| Optimization | Before | After | Delta / Outcome |
| :--- | :--- | :--- | :--- |
| Tokenizer RAM (E5 + SigLIP 2) | `559 MB` peak / `362 MB` resident (`tokenizer.json`, `50 MB` disk) | **`83.7 MB`** (`sentencepiece` `.model`, `9.3 MB` disk) | **`-475 MB` peak** (100% token ID parity) |
| 8x concurrent `2560x1440` peak RSS | `1572.4 MB` (exceeds `1536 MiB` limit) | **`1046–1099 MB`** pytest / **`~945 MB`** standalone | **`-473 to -627 MB`** (safe inside `1536 MiB`) |
| Idle unload physical RSS reclaim | `688.0 MB` retained + C++ teardown hang | **`-913.1 MB` reclaimed in `< 5 ms`** (`os._exit(0)`) | Parent returns to **`36.9–51.4 MB` RSS** |
| `deploy-py-intel` image size | `1.64 GB` (duplicate `chown -R` OverlayFS layer + OpenCV GUI) | **`198.4 MiB`** compressed pull (`574 MB` rootfs, `has_torch=False`) | **`-65%` unpacked**, fits `< 1 GiB` stack pull |
| Warm inference latency (2 CPU threads) | — | E5 `4.8 ms`, SigLIP 2 text `37.8 ms` (combined `42.6 ms`), OCR `338.1 ms`, SigLIP 2 vision `199.7 ms` | Supports `14.94 QPS` warm hybrid search |

## Trade-offs & Migration Thresholds

### Trade-offs Accepted

- **JPEG Thumbnails (~15–20% Larger Than WebP)**: Choosing pure-Go JPEG quality 82 (`25–40 KB` per 480px thumbnail) sacrifices modest bandwidth vs. WebP in exchange for `CGO_ENABLED=0` static builds and zero native codec CVEs.
- **Transient Allocation Inside `x/image/draw.BiLinear`**: Live `pprof` (`alloc_space`) revealed `kernelScaler.makeTmpBuf` accounts for `70.12%` of transient allocations during heavy PNG resizing. Because `THUMB_WORKERS=4` caps live heap at `51.55 MB` and GC CPU remains `0.76%`, we keep stdlib/x-image simplicity over writing a custom SIMD scaler.
- **Warm-Up Penalty After 10-Minute Idle Unload**: Terminating the `spawn` worker saves `~913 MB` of idle RAM at the cost of a ~`4 s` cold reload on the first query after 10 minutes of inactivity. Go's `380 ms` FTS graceful degradation + detached background warmup hides this latency from `Cmd+K` users.
- **Disabling ORT Prepacking Trades Minor CPU Latency for ~600 MB RAM**: Warm `EncodeQuery` moved from `~28 ms` (prepacked) to `42.6 ms` (unprepacked), well within the `380 ms` interactive budget while making 2C4G stability possible.

### Quantified Migration Thresholds

| Subsystem | Stay on Current Design | Migrate When Exceeding | Target Evolution |
| :--- | :--- | :--- | :--- |
| **Go Thumbnailing** | `< 80` images/sec sustained (`4` workers, `< 60 MB` live heap) | Sustained `> 200` images/sec or mandatory AVIF/WebP output for public CDN egress | Dedicated stateless media worker sidecar (`libvips`/imgproxy) behind the same derived-blob interface |
| **ONNX CPU Inference** | `< 20` concurrent `Cmd+K` search users or `< 500` screenshots/hour on 2C4G | Sustained `> 30` search QPS or `> 1,000` images/hour batch OCR | Enable ORT prepacking on `>= 8 GB` RAM hosts, add `CUDAExecutionProvider` / TensorRT, or horizontally scale stateless `py-intel` replicas |
| **Idle Unload Policy** | Personal/homelab usage with bursty sessions | Always-active team deployment (`> 1` query/min) | Set `IDLE_UNLOAD_SECONDS=0` (keep worker warm permanently) on `>= 4 GB` dedicated nodes |
