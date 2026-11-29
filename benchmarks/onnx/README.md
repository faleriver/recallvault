# ONNX Runtime CPU Benchmarks (`services/py-intel`)

This directory records reproducible ONNX Runtime CPU measurements used in RecallVault's Architecture Decision Records (ADRs) and README.

## Day-1 Baseline Spike (`spike_baseline.json`)

Executed via `uv run python ../../benchmarks/onnx/spike_models.py` inside `services/py-intel/` with `ONNX_INTRA_THREADS=2`, `MALLOC_ARENA_MAX=2`, and `CPUExecutionProvider` (`arena_extend_strategy=kSameAsRequested`).

### Key Findings

1. **Subprocess-Isolated Idle Unload Reclaims 96% RSS**:
   - Parent gRPC process baseline: **51.1 MB RSS**
   - Worker subprocess peak (RapidOCR + E5-Small quantized + SigLIP 2 vision & text quantized all resident): **1272.1 MB RSS** (comfortably below 1536 MB 2C4G limit)
   - Parent RSS immediately after worker subprocess termination: **51.4 MB RSS** (OS reclaims physical pages immediately, avoiding Linux glibc malloc arena retention).

2. **Bilingual Query Latency (2 CPU Threads)**:
   - `multilingual-e5-small` quantized (384-dim): **3.5 ms / text** (13.8 ms for 4 texts)
   - `SigLIP 2` text quantized (768-dim): **23.9 ms / query** (47.8 ms for 2 queries)
   - Combined warm `EncodeQuery` latency: **~28 ms** (meets `<30 ms` target for `Cmd+K`)
   - `SigLIP 2` vision quantized (768-dim): **144 ms / image** (288.3 ms for 2 images)

3. **Bilingual Retrieval Margin & Score Calibration**:
   - E5-Small cross-lingual (ZH query → EN error log): `0.8608` vs unrelated `0.7280`.
   - SigLIP 2 EN (`"dark terminal error screenshot with red border"`): `0.1734` vs `0.0232` (**7.5x margin**).
   - SigLIP 2 ZH (`"蓝天黄太阳绿草地"`): `0.1048` vs `0.0291` (**3.6x margin**).
   - **Important calibration note**: SigLIP 2 uses sigmoid contrastive training, so strong positive matches have lower absolute cosine values (`~0.10–0.17`) than E5 (`~0.80–0.88`). Downstream search MUST use Reciprocal Rank Fusion (RRF) rather than absolute cosine thresholds.

4. **Packaging Optimization**:
   - Excluding `opencv-python` via `[tool.uv] exclude-dependencies` in favor of `opencv-python-headless` eliminates 75.6 MiB of GUI wheel bloat and `libGL` system dependencies.

## Optimization Round 2 — 8× Concurrent `2560×1440` Stress Test (`Step 1a`)

Real gRPC end-to-end stress test (`services/py-intel/tests/test_integration_onnx.py`) firing 8 concurrent `2560×1440` screenshots (`AnalyzeBatch`) + bilingual `EncodeQuery` (`include_image_space=True`):

| Optimization Step | 8× `2560×1440` Peak RSS (pytest parent + worker) | Notes |
| --- | --- | --- |
| Baseline (default RapidOCR threads `-1` + ORT CPU arenas + ORT prepacking + HF `tokenizers` JSON) | `1572.4 MB` | Exceeds `1536 MB` 2C4G limit! |
| Cap `RapidOCR(intra_op=2, inter_op=1)` + `enable_cpu_mem_arena=False` + `session.disable_prepacking=1` + `malloc_trim(0)` | `1512.2 MB` (worker ONNX sessions cut to `579 MB`, exposed `559 MB` peak from `tokenizers` JSON!) | Uncovered massive Rust `tokenizer.json` heap overhead |
| Replace HF `tokenizers` JSON (`50 MB` disk, `559 MB` peak RAM) with native `sentencepiece` `.model` (`9.3 MB` disk, `83.7 MB` RAM, 100% bit-for-bit ID parity) | **`1046–1099 MB`** (`~945 MB` in standalone production) | **-500 MB peak savings**, comfortably under `1450 MB` safety cap |
| Idle unload via `os._exit(0)` in `spawn` worker | **`-913.1 MB` reclaimed in `<5ms`** | Avoids 1–2s ONNX C++ destructor delay & glibc arena retention |

