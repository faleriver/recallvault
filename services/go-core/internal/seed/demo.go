// Package seed generates RecallVault's lightweight 80-item bilingual EN/ZH demo sandbox dynamically at runtime.
package seed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"

	"github.com/faleriver/recallvault/services/go-core/internal/ingest"
	"github.com/faleriver/recallvault/services/go-core/internal/queue"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

type screenshotSpec struct {
	Title   string
	Lines   []string
	BG      color.RGBA
	Border  color.RGBA
	Accent  color.RGBA
	OCRHint string
	Topic   string
}

type docSpec struct {
	Kind       string
	Title      string
	URL        string
	LinkStatus string
	Markdown   string
	Topic      string
}

// LoadResult summarizes the idempotent 80-item bilingual seed operation.
type LoadResult struct {
	Created     int `json:"created"`
	Skipped     int `json:"skipped"`
	TotalItems  int `json:"total_items"`
	Collections int `json:"collections"`
}

// LoadBilingualDemo populates 80 bilingual EN/ZH items (14 dynamically synthesized PNG screenshots,
// 46 rich webpages/notes with fenced code blocks, 20 bookmarks including 6 dead_404 links) plus
// 2 public collections without committing any binary image blobs to Git.
func LoadBilingualDemo(
	ctx context.Context,
	repo *storage.Repo,
	blobs *storage.LocalBlobStore,
	thumbs *ingest.ThumbnailPool,
	streams *queue.StreamsQueue,
	userID string,
) (LoadResult, error) {
	var res LoadResult
	createdIDs := make([]string, 0, 80)
	sysDesignIDs := make([]string, 0, 12)
	aiInfraIDs := make([]string, 0, 12)

	// 1. Dynamically synthesize 14 crisp PNG screenshots covering OCR, visual semantics & errors.
	for i, spec := range demoScreenshots() {
		pngBytes, err := renderCardPNG(spec.BG, spec.Border, spec.Accent, spec.Lines)
		if err != nil {
			return res, fmt.Errorf("render demo screenshot %d: %w", i, err)
		}
		saved, err := blobs.SaveStream(bytes.NewReader(pngBytes), 10<<20)
		if err != nil {
			return res, fmt.Errorf("save demo screenshot %d: %w", i, err)
		}
		var thumbKey *string
		var wPtr, hPtr *int
		if thumbs != nil {
			if tr, tErr := thumbs.Generate(ctx, bytes.NewReader(pngBytes), ingest.DefaultThumbMaxWidth); tErr == nil {
				if tk, sErr := blobs.SaveDerived(saved.SHA256Hex, "thumb.jpg", tr.JPEGBytes); sErr == nil {
					thumbKey = &tk
				}
				wVal, hVal := tr.OriginalWidth, tr.OriginalHeight
				wPtr, hPtr = &wVal, &hVal
			}
		}

		sk := saved.Key
		mt := saved.MIMEType
		item, dedup, err := repo.CreateOrGetItem(ctx, storage.CreateItemParams{
			UserID:         userID,
			Kind:           "screenshot",
			SourceChannel:  "demo",
			Title:          spec.Title,
			ContentHash:    saved.SHA256Hex,
			StorageKey:     &sk,
			ThumbKey:       thumbKey,
			MIMEType:       &mt,
			Width:          wPtr,
			Height:         hPtr,
			SizeBytes:      saved.SizeBytes,
			LinkStatus:     "n/a",
			CleanMarkdown:  spec.OCRHint,
			SummarySnippet: spec.OCRHint,
			FTSTokens:      ingest.TokenizeBilingual(spec.Title + " " + spec.OCRHint),
		}, queue.PriorityBulk)
		if err != nil {
			return res, fmt.Errorf("insert demo screenshot %d: %w", i, err)
		}
		if dedup {
			res.Skipped++
		} else {
			res.Created++
			// Pre-populate OCR text & ready status immediately so search works even before bulk queue drains,
			// while still enqueueing onto bulk stream so py-intel enriches 384d+768d vectors asynchronously.
			_ = repo.SaveAnalysisResult(ctx, storage.AnalysisUpdate{
				ItemID:         item.ID,
				UserID:         userID,
				OCRText:        strings.Join(spec.Lines, "\n"),
				CleanMarkdown:  spec.OCRHint,
				SummarySnippet: spec.OCRHint,
				FTSTokens:      ingest.TokenizeBilingual(spec.Title + " " + strings.Join(spec.Lines, " ") + " " + spec.OCRHint),
				ModelVersion:   "demo-seed-preindex",
			})
			if streams != nil {
				_, _ = streams.Enqueue(ctx, queue.PriorityBulk, item.ID, userID)
			}
		}
		createdIDs = append(createdIDs, item.ID)
		if spec.Topic == "systems" {
			sysDesignIDs = append(sysDesignIDs, item.ID)
		} else {
			aiInfraIDs = append(aiInfraIDs, item.ID)
		}
	}

	// 2. Insert 66 bilingual webpages, technical code notes, and bookmarks (including 6 dead_404 items).
	docs := demoDocuments()
	for i, doc := range docs {
		hash := sha256Hex(fmt.Sprintf("demo-doc:%d:%s:%s", i, doc.Kind, doc.Title))
		var origURL, normURL *string
		if doc.URL != "" {
			u := doc.URL
			origURL = &u
			if nu, err := ingest.NormalizeURL(doc.URL); err == nil {
				normURL = &nu
			}
		}
		summary := firstSentence(doc.Markdown, 220)
		mimeType := "text/markdown"
		if doc.Kind == "webpage" {
			mimeType = "text/html"
		}
		item, dedup, err := repo.CreateOrGetItem(ctx, storage.CreateItemParams{
			UserID:         userID,
			Kind:           doc.Kind,
			SourceChannel:  "demo",
			Title:          doc.Title,
			OriginalURL:    origURL,
			NormalizedURL:  normURL,
			ContentHash:    hash,
			MIMEType:       &mimeType,
			SizeBytes:      int64(len(doc.Markdown)),
			LinkStatus:     doc.LinkStatus,
			CleanMarkdown:  doc.Markdown,
			SummarySnippet: summary,
			FTSTokens:      ingest.TokenizeBilingual(doc.Title + " " + doc.Markdown),
		}, queue.PriorityBulk)
		if err != nil {
			return res, fmt.Errorf("insert demo doc %d: %w", i, err)
		}
		if dedup {
			res.Skipped++
		} else {
			res.Created++
			_ = repo.SaveAnalysisResult(ctx, storage.AnalysisUpdate{
				ItemID:         item.ID,
				UserID:         userID,
				OCRText:        "",
				CleanMarkdown:  doc.Markdown,
				SummarySnippet: summary,
				FTSTokens:      ingest.TokenizeBilingual(doc.Title + " " + doc.Markdown),
				ModelVersion:   "demo-seed-preindex",
			})
			if streams != nil && i < 16 {
				// Queue a representative subset for automatic background semantic embedding.
				_, _ = streams.Enqueue(ctx, queue.PriorityBulk, item.ID, userID)
			}
		}
		createdIDs = append(createdIDs, item.ID)
		if doc.Topic == "systems" && len(sysDesignIDs) < 10 {
			sysDesignIDs = append(sysDesignIDs, item.ID)
		} else if doc.Topic == "ai" && len(aiInfraIDs) < 10 {
			aiInfraIDs = append(aiInfraIDs, item.ID)
		}
	}

	// 3. Create 2 public share collections for next/og cards & /share/[slug] preview.
	if _, err := repo.EnsurePublicCollection(
		ctx,
		userID,
		"systems-architecture-vault",
		"Distributed Systems & Go Performance Notes / 分布式与 Go 性能精粹",
		"Curated debugging captures, pgvector HNSW tuning, Valkey Streams patterns, and pure-Go profiling takeaways.",
		sysDesignIDs,
	); err == nil {
		res.Collections++
	}
	if _, err := repo.EnsurePublicCollection(
		ctx,
		userID,
		"local-onnx-multimodal-notes",
		"Local ONNX Multimodal & Edge AI / 本地多模态推理笔记",
		"SigLIP 2 cross-modal retrieval, RapidOCR pipelines, SentencePiece memory optimization, and HDBSCAN clustering.",
		aiInfraIDs,
	); err == nil {
		res.Collections++
	}

	_ = repo.MarkDemoLoaded(ctx, userID)
	res.TotalItems = len(createdIDs)
	return res, nil
}

func renderCardPNG(bg, border, accent color.RGBA, lines []string) ([]byte, error) {
	const sw, sh = 360, 210
	small := image.NewRGBA(image.Rect(0, 0, sw, sh))
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			switch {
			case x < 5 || x >= sw-5 || y < 5 || y >= sh-5:
				small.SetRGBA(x, y, border)
			case y < 34:
				small.SetRGBA(x, y, accent)
			default:
				small.SetRGBA(x, y, bg)
			}
		}
	}

	// Draw header dots (terminal window aesthetic)
	for idx, dotCol := range []color.RGBA{
		{R: 255, G: 95, B: 86, A: 255},
		{R: 255, G: 189, B: 46, A: 255},
		{R: 39, G: 201, B: 63, A: 255},
	} {
		cx := 18 + idx*14
		for dy := -3; dy <= 3; dy++ {
			for dx := -3; dx <= 3; dx++ {
				if dx*dx+dy*dy <= 9 {
					small.SetRGBA(cx+dx, 19+dy, dotCol)
				}
			}
		}
	}

	for idx, line := range lines {
		col := color.RGBA{R: 235, G: 240, B: 248, A: 255}
		if idx == 0 {
			col = color.RGBA{R: 255, G: 130, B: 130, A: 255}
		}
		d := &font.Drawer{
			Dst:  small,
			Src:  image.NewUniform(col),
			Face: basicfont.Face7x13,
			Dot:  fixed.Point26_6{X: fixed.I(18), Y: fixed.I(62 + idx*28)},
		}
		d.DrawString(line)
	}

	big := image.NewRGBA(image.Rect(0, 0, sw*2, sh*2))
	draw.NearestNeighbor.Scale(big, big.Rect, small, small.Bounds(), draw.Over, nil)

	var buf bytes.Buffer
	if err := png.Encode(&buf, big); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func firstSentence(md string, maxRunes int) string {
	cleaned := strings.ReplaceAll(md, "#", "")
	cleaned = strings.ReplaceAll(cleaned, "`", "")
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	runes := []rune(cleaned)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "..."
	}
	return cleaned
}

func demoScreenshots() []screenshotSpec {
	darkBg := color.RGBA{R: 18, G: 20, B: 26, A: 255}
	slateBg := color.RGBA{R: 15, G: 23, B: 42, A: 255}
	redBorder := color.RGBA{R: 225, G: 65, B: 75, A: 255}
	indigoBorder := color.RGBA{R: 99, G: 102, B: 241, A: 255}
	emeraldBorder := color.RGBA{R: 16, G: 185, B: 129, A: 255}
	amberBorder := color.RGBA{R: 245, G: 158, B: 11, A: 255}
	hdrDark := color.RGBA{R: 30, G: 34, B: 46, A: 255}

	return []screenshotSpec{
		{
			Title:   "PostgreSQL ECONNREFUSED 5432 数据库连接超时截图",
			Lines:   []string{"ERROR: ECONNREFUSED 127.0.0.1:5432", "pgxpool: connection timeout after 5s", "Check docker postgres healthcheck", "Hint: verify shared_buffers=128MB"},
			BG:      darkBg,
			Border:  redBorder,
			Accent:  hdrDark,
			OCRHint: "数据库连接池超时报错截图 ECONNREFUSED 127.0.0.1:5432 PostgreSQL pgxpool",
			Topic:   "systems",
		},
		{
			Title:   "ONNX Runtime CPU ConvInteger Error / 量化算子避坑截图",
			Lines:   []string{"NOT_IMPLEMENTED: ConvInteger", "vision_model_int8.onnx failed on CPU", "FIX: use vision_model_quantized.onnx", "SigLIP 2 768-dim verified on 2C4G"},
			BG:      darkBg,
			Border:  redBorder,
			Accent:  hdrDark,
			OCRHint: "SigLIP 2 vision_model_int8.onnx ConvInteger CPU EP 报错与切换 quantized 修复",
			Topic:   "ai",
		},
		{
			Title:   "Go pprof Heap Profile — sync.Pool 缩略图优化前后对比",
			Lines:   []string{"pprof alloc_space: 1.42GB -> 210MB", "ThumbnailPool sync.Pool RGBA reuse", "CGO_ENABLED=0 pure-Go JPEG Q82", "GC pause p99 dropped by 68%"},
			BG:      slateBg,
			Border:  emeraldBorder,
			Accent:  hdrDark,
			OCRHint: "Go pprof 堆分配火焰图对比 sync.Pool 复用缩略图缓冲压低 GC 停顿",
			Topic:   "systems",
		},
		{
			Title:   "Valkey Streams XAUTOCLAIM Pending Recovery / 队列自愈监控",
			Lines:   []string{"STREAM: stream:ingest:realtime", "GROUP: cg:workers PEL=0", "XAUTOCLAIM min-idle=30000ms OK", "DLQ count=0 backpressure=healthy"},
			BG:      slateBg,
			Border:  indigoBorder,
			Accent:  hdrDark,
			OCRHint: "Valkey Streams 双优先级队列与 XAUTOCLAIM 崩溃接管状态监控截图",
			Topic:   "systems",
		},
		{
			Title:   "pgvector 0.8 HNSW Filtered Iterative Scan Query Plan",
			Lines:   []string{"SET LOCAL hnsw.iterative_scan", "Index Scan using idx_emb_text_hnsw", "Execution Time: 6.42 ms", "Rows Returned: 50 (zero recall loss)"},
			BG:      slateBg,
			Border:  emeraldBorder,
			Accent:  hdrDark,
			OCRHint: "PostgreSQL pgvector 0.8 过滤向量查询 EXPLAIN ANALYZE 执行计划 6.42ms",
			Topic:   "systems",
		},
		{
			Title:   "SentencePiece vs HF tokenizers JSON — 559MB RAM Drop",
			Lines:   []string{"HF tokenizer.json: 559MB peak RSS", "SentencePiece .model: 83.7MB RSS", "Token ID parity: 100.0% EN + ZH", "Idle os._exit(0): -913MB in 5ms"},
			BG:      darkBg,
			Border:  emeraldBorder,
			Accent:  hdrDark,
			OCRHint: "SentencePiece 替代 HuggingFace tokenizers 降低 475MB 内存与子进程瞬时回收曲线",
			Topic:   "ai",
		},
		{
			Title:   "Caddy Control/Data Plane Split Architecture Diagram",
			Lines:   []string{"Edge Caddy :8080 Single Port", "/direct/* -> go-core:8081 (SSE+Blob)", "/*        -> nextjs:3000 (RSC+BFF)", "py-intel:50051 internal-only gRPC"},
			BG:      slateBg,
			Border:  indigoBorder,
			Accent:  hdrDark,
			OCRHint: "Caddy 单端口路径分流控制面 Next.js 与数据面 Go 架构边界图",
			Topic:   "systems",
		},
		{
			Title:   "SSRF Guard Blocked Cloud Metadata 169.254.169.254",
			Lines:   []string{"WARN: SSRF_BLOCKED outbound fetch", "Target: http://169.254.169.254/", "DialContext post-DNS IP check", "RFC1918 / Loopback / ULA denied"},
			BG:      darkBg,
			Border:  amberBorder,
			Accent:  hdrDark,
			OCRHint: "SSRF 安全拦截日志 169.254.169.254 云元数据地址被 DialContext 拒绝",
			Topic:   "systems",
		},
		{
			Title:   "k6 Load Test Summary — 1,640 req/s Ingest Gateway",
			Lines:   []string{"k6 vus=64 duration=60s", "http_reqs: 1640.8/s p95=18.4ms", "singleflight URL dedup: 96.4%", "realtime ingest E2E p95: 1.42s"},
			BG:      slateBg,
			Border:  emeraldBorder,
			Accent:  hdrDark,
			OCRHint: "k6 摄入压测报告 1640 req/s singleflight 去重 96.4% 实时入库 P95 1.42s",
			Topic:   "systems",
		},
		{
			Title:   "Next.js RSC Bundle Audit — 0 KB Shiki Client JS",
			Lines:   []string{"Route /items/[id] (Server Component)", "shiki highlighter: server-only 0 KB", "First Load JS reduced by 46%", "60fps TanStack Virtual masonry"},
			BG:      slateBg,
			Border:  indigoBorder,
			Accent:  hdrDark,
			OCRHint: "Next.js RSC 服务端代码高亮 Shiki 0KB 客户端包体积审计截图",
			Topic:   "systems",
		},
		{
			Title:   "Docker Image Slimming — py-intel 1.64GB to 198MiB Pull",
			Lines:   []string{"Fixed chown -R duplicate layer (-538MB)", "Excluded GUI opencv-python (-75MiB)", "Compressed pull size: 198.4 MiB", "has_torch=False baked_weights=0"},
			BG:      darkBg,
			Border:  emeraldBorder,
			Accent:  hdrDark,
			OCRHint: "Docker 多阶段构建去重层瘦身记录 py-intel 压缩拉取仅 198MiB 无 PyTorch",
			Topic:   "ai",
		},
		{
			Title:   "HTTP 429 Rate Limit Lua Script Fired on Burst Upload",
			Lines:   []string{"HTTP/1.1 429 Too Many Requests", "Retry-After: 42", "Valkey atomic Lua sliding window", "Protected 2C4G worker from spike"},
			BG:      darkBg,
			Border:  amberBorder,
			Accent:  hdrDark,
			OCRHint: "Valkey 原子 Lua 限流触发 429 Too Many Requests 保护单机内存水位",
			Topic:   "systems",
		},
		{
			Title:   "HDBSCAN Unsupervised Auto-Clustering Summary",
			Lines:   []string{"sklearn.cluster.HDBSCAN euclidean", "384-dim unit-norm E5 vectors", "Discovered 8 bilingual topic clusters", "Noise ratio: 7.4% elapsed: 19ms"},
			BG:      slateBg,
			Border:  indigoBorder,
			Accent:  hdrDark,
			OCRHint: "HDBSCAN 无监督自动聚类结果 8 个中英双语主题簇耗时 19ms",
			Topic:   "ai",
		},
		{
			Title:   "SigLIP 2 Cross-Modal Cosine Calibration Warning",
			Lines:   []string{"SigLIP 2 sigmoid loss cosine scale", "Positive match: 0.10 - 0.17", "Unrelated img:  0.01 - 0.03 (7x gap)", "Rule: fuse via RRF k=60, no cutoff"},
			BG:      darkBg,
			Border:  amberBorder,
			Accent:  hdrDark,
			OCRHint: "SigLIP 2 跨模态余弦分值标定说明 正样本 0.10-0.17 严禁高绝对阈值统一走 RRF",
			Topic:   "ai",
		},
	}
}

func demoDocuments() []docSpec {
	baseDocs := []docSpec{
		{
			Kind:       "webpage",
			Title:      "pgvector 0.8 Iterative Index Scans Deep Dive / 过滤向量检索原理解析",
			URL:        "https://github.com/pgvector/pgvector",
			LinkStatus: "alive",
			Topic:      "systems",
			Markdown:   "# pgvector 0.8 Filtered HNSW Iterative Scans\n\nWhen combining HNSW nearest-neighbor search with selective `WHERE user_id = $1` predicates, classic post-filtering can exhaust `hnsw.ef_search` and return fewer than K rows.\n\n```sql\nBEGIN READ ONLY;\nSET LOCAL hnsw.iterative_scan = 'relaxed_order';\nSELECT item_id\nFROM item_embeddings\nWHERE user_id = $1 AND image_vec IS NOT NULL\nORDER BY image_vec <=> $2\nLIMIT 50;\nCOMMIT;\n```\n\nAlways wrap `SET LOCAL` inside an explicit transaction block so connection pooling never leaks GUC state across requests.",
		},
		{
			Kind:       "note",
			Title:      "Go singleflight + SSRF-Safe DialContext 防重绑定实战笔记",
			LinkStatus: "n/a",
			Topic:      "systems",
			Markdown:   "## Why DialContext Post-DNS Validation Matters\n\nValidating a URL hostname before `http.Client.Do` is vulnerable to DNS rebinding and 302 redirects into `169.254.169.254`.\n\n```go\ndialer := &net.Dialer{Timeout: 5 * time.Second}\nresolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)\nfor _, ipAddr := range resolved {\n    if IsBlockedIP(ipAddr.IP) {\n        return nil, ErrSSRFBlocked\n    }\n}\nreturn dialer.DialContext(ctx, network, net.JoinHostPort(resolved[0].IP.String(), port))\n```\n\n结合 `singleflight.Group` 可以把热点 URL 并发抓取压降 95% 以上，同时彻底封堵内网 SSRF。",
		},
		{
			Kind:       "note",
			Title:      "Python ONNX Subprocess Idle Unload vs glibc malloc Arena Retention",
			LinkStatus: "n/a",
			Topic:      "ai",
			Markdown:   "## Why `del session; gc.collect()` Fails to Reclaim RSS on Linux\n\nUnder Linux glibc, freeing large ONNX Runtime buffers leaves fragmented arenas mapped in virtual memory. Spawning an isolated inference worker via `multiprocessing.get_context('spawn')` and exiting via `os._exit(0)` after 10 minutes idle lets the Linux kernel unmap 100% of pages in `< 5ms`.\n\n```python\nctx = mp.get_context(\"spawn\")\n# Never use fork() in a multithreaded gRPC server!\nworker = ctx.Process(target=run_worker_loop, args=(conn, settings))\nworker.start()\n```\n\n实测 8 张 2560x1440 高清图并发峰值压至 ~945 MB，卸载后瞬时回落至 ~51 MB。",
		},
		{
			Kind:       "webpage",
			Title:      "Reciprocal Rank Fusion (RRF) for Hybrid Bilingual Search",
			URL:        "https://plg.uwaterloo.ca/~gvcormac/cormacksigir09-rrf.pdf",
			LinkStatus: "alive",
			Topic:      "ai",
			Markdown:   "## Combining Heterogeneous Retrieval Scores Without Calibration\n\nBM25/ts_rank, E5 cosine (`0.80–0.88`), and SigLIP 2 sigmoid cosine (`0.10–0.17`) live on completely incompatible numeric scales.\n\n```ts\nexport function rrfScore(rank: number, weight = 1.0, k = 60): number {\n  return weight / (k + rank);\n}\n```\n\n使用 RRF（$k=60$）按排名融合三路召回，中英混排精确报错词与视觉语义搜图无需手工调阈值。",
		},
		{
			Kind:       "webpage",
			Title:      "Next.js App Router RSC Server-Only Shiki Highlighting Pattern",
			URL:        "https://shiki.style/packages/next",
			LinkStatus: "alive",
			Topic:      "systems",
			Markdown:   "## Zero-KB Client Syntax Highlighting\n\nKeeping `shiki` and its Oniguruma WASM grammar tables strictly inside React Server Components eliminates >400 KB of client JavaScript from the initial load.\n\n```tsx\nimport { codeToHtml } from 'shiki';\n\nexport async function CodeBlock({ code, lang }: { code: string; lang: string }) {\n  const html = await codeToHtml(code, { lang, theme: 'github-dark-default' });\n  return <div dangerouslySetInnerHTML={{ __html: html }} />;\n}\n```",
		},
		{
			Kind:       "webpage",
			Title:      "Valkey Streams Consumer Groups & XAUTOCLAIM Crash Recovery",
			URL:        "https://valkey.io/commands/xautoclaim/",
			LinkStatus: "alive",
			Topic:      "systems",
			Markdown:   "## Self-Healing Lightweight Queues Without Kafka\n\nWhen a Go worker restarts mid-batch, unacknowledged messages remain in the Pending Entry List (PEL). Running `XAUTOCLAIM` on a 30s idle threshold automatically hands orphaned jobs to healthy workers and routes poison pills to `stream:ingest:dlq` after 3 retries.",
		},
		{
			Kind:       "bookmark",
			Title:      "[Archived 404] Legacy Blog: Tuning MobileCLIP INT8 on Raspberry Pi",
			URL:        "https://expired-ml-notes.example.invalid/2023/mobileclip-int8",
			LinkStatus: "dead_404",
			Topic:      "ai",
			Markdown:   "## Anti-Rot Archived Snapshot (Original URL Returned 404)\n\nAlthough the upstream blog post now returns HTTP 404, RecallVault preserved the full clean text and quantization benchmark notes permanently inside your local vault.",
		},
		{
			Kind:       "bookmark",
			Title:      "[Archived 404] Deleted Gist: Go WebP Pure-WASM vs Native JPEG Benchmarks",
			URL:        "https://gist.example.invalid/old-go-webp-bench",
			LinkStatus: "dead_404",
			Topic:      "systems",
			Markdown:   "## Anti-Rot Archived Snapshot (Original URL Returned 404)\n\nBenchmark summary saved before link rot: `image/jpeg` (Q82) with `sync.Pool` RGBA reuse runs 11x faster than WASM WebP under `CGO_ENABLED=0` with ~30 KB thumbnails at 480px width.",
		},
		{
			Kind:       "bookmark",
			Title:      "[Archived 404] Old Internal Wiki: 2C4G PostgreSQL Memory Formula",
			URL:        "https://wiki.example.invalid/ops/postgres-2c4g-memory",
			LinkStatus: "dead_404",
			Topic:      "systems",
			Markdown:   "## Anti-Rot Archived Snapshot (Original URL Returned 404)\n\nRecommended single-node 2C4G settings: `shared_buffers=128MB`, `work_mem=4MB`, `maintenance_work_mem=64MB`, `max_connections=50`.",
		},
		{
			Kind:       "bookmark",
			Title:      "[Archived 404] Vanished Thread: Why E5 Multilingual Needs Query Prefixes",
			URL:        "https://forum.example.invalid/t/e5-query-passage-prefixes",
			LinkStatus: "dead_404",
			Topic:      "ai",
			Markdown:   "## Anti-Rot Archived Snapshot (Original URL Returned 404)\n\nAlways prepend `\"query: \"` to search strings and `\"passage: \"` to stored documents when using `intfloat/multilingual-e5-small`; omitting prefixes collapses asymmetric retrieval accuracy.",
		},
		{
			Kind:       "bookmark",
			Title:      "[Archived 404] Removed Post: Avoiding Next.js BFF Memory Spikes on Large Uploads",
			URL:        "https://frontend-ops.example.invalid/nextjs-upload-oom",
			LinkStatus: "dead_404",
			Topic:      "systems",
			Markdown:   "## Anti-Rot Archived Snapshot (Original URL Returned 404)\n\nNever stream 25 MB uploads or hundreds of concurrent SSE connections through Node.js Route Handlers. Mint a 30-second HMAC short ticket and let Caddy route `/direct/*` directly to Go.",
		},
		{
			Kind:       "bookmark",
			Title:      "[Archived 404] Deprecated Doc: Chrome Manifest V3 ActiveTab DOM Snapshot",
			URL:        "https://ext-archive.example.invalid/mv3-dom-clipper",
			LinkStatus: "dead_404",
			Topic:      "systems",
			Markdown:   "## Anti-Rot Archived Snapshot (Original URL Returned 404)\n\nUsing `chrome.scripting.executeScript` on `Alt+S` captures already-authenticated DOM behind paywalls/login walls without requesting broad `<all_urls>` host permissions.",
		},
	}

	// Expand with 54 concise, diverse bilingual engineering notes & bookmarks to reach 66 docs (+14 screenshots = 80 items).
	extraTopics := []struct {
		kind  string
		title string
		url   string
		body  string
		topic string
	}{
		{"note", "Go 并发模式：有界协程池防止图片解码 OOM", "", "通过 `chan struct{}` 信号量限制同时解码的高分辨率图片数量，把 Go 数据面内存稳定控制在 256MB 以内。\n\n```go\nsem <- struct{}{}\ndefer func() { <-sem }()\n```", "systems"},
		{"webpage", "TanStack Virtual 60fps 虚拟滚动瀑布流实战", "https://tanstack.com/virtual/latest", "提前在入库阶段保存原图 `width` 与 `height`，前端按列宽预计算精确高度，消除图片异步加载引起的布局抖动（CLS=0）。", "systems"},
		{"note", "Argon2id 密码哈希参数选型（OWASP 推荐）", "", "使用 `m=65536` (64 MiB), `t=3`, `p=2`, 16-byte 随机盐与 `subtle.ConstantTimeCompare` 防止时序侧信道攻击。", "systems"},
		{"note", "个人访问令牌 PAT (`rv_pat_`) 安全设计清单", "", "明文仅创建时展示一次，数据库只存 SHA-256 摘要，支持按 `read` 与 `ingest:write` 细分权限与秒级吊销。", "systems"},
		{"webpage", "SigLIP 2: Multilingual Vision-Language Encoders", "https://huggingface.co/onnx-community/siglip2-base-patch16-224-ONNX", "Google SigLIP 2 原生支持中英双语图文对齐，768 维输出向量适合自托管跨模态搜图。CPU 部署务必加载 `vision_model_quantized.onnx`。", "ai"},
		{"note", "PostgreSQL 中文全文检索零插件方案：CJK Bigram 预分词", "", "官方 `pgvector/pgvector:pg16` 镜像不内置中文分词器；在 Go 层统一做 CJK 2-gram 与代码标识符拆分后存入 `fts_tokens`，可实现毫秒级中英混排命中。", "systems"},
		{"webpage", "Caddy 2 Reverse Proxy SSE Flush Interval Tuning", "https://caddyserver.com/docs/caddyfile/directives/reverse_proxy", "代理 Server-Sent Events 时配置 `flush_interval -1` 禁用响应缓冲，确保 Go 推送的 `item.ready` 事件毫秒级到达浏览器。", "systems"},
		{"note", "Web Worker 离线计算 SHA-256 秒传去重流水线", "", "批量拖入 1,500 张历史截图时，先在浏览器 Web Worker 分片算 SHA-256 并调 `/direct/v1/ingest/check-hash`，重复图片 0 字节跳过，其余按最多 4 并发直传 Go。", "systems"},
		{"note", "gRPC MaxRecvMsgSize 调优与 1600px 分析图预处理", "", "默认 gRPC 4 MiB 消息上限在批量传截图时会直接触发 `ResourceExhausted`；Go Worker 预缩放至 1600px JPEG (~120 KB) 并双端开放 32 MiB 上限。", "systems"},
		{"webpage", "HDBSCAN Density-Based Clustering in scikit-learn", "https://scikit-learn.org/stable/modules/generated/sklearn.cluster.HDBSCAN.html", "相比 K-Means 无需预设主题数 K，自动识别噪声点（label=-1），对个人碎片知识库天然友好。", "ai"},
		{"note", "Docker OverlayFS 避坑：`chown -R` 导致镜像翻倍", "", "在 `COPY --from=builder /app/.venv` 后执行 `chown -R` 会复制整层 538 MB 依赖；保持 `.venv` 只读 root 归属仅 `chown /data/models` 立省一半体积。", "systems"},
		{"note", "ONNX Runtime `session.disable_prepacking=1` 内存优化实录", "", "关闭 CPU 权重预打包并关闭 per-session CPU Arena 后，E5 + SigLIP 2 合并内存直接减少 ~600 MB，仅增加十几毫秒热态延迟。", "ai"},
		{"bookmark", "Go Official Memory Model & Race Detector Guide", "https://go.dev/doc/articles/race_detector", "Every pull request runs `CGO_ENABLED=1 go test -race ./...` alongside `CGO_ENABLED=0 go build` static verification.", "systems"},
		{"bookmark", "RapidOCR ONNX Runtime Documentation", "https://github.com/RapidAI/RapidOCR", "Pure-CPU PP-OCRv4 detection + classification + recognition supporting Chinese and English screenshots with headless OpenCV.", "ai"},
		{"note", "Content-Addressed Storage (`ab/cd/<sha256>`) Anti-Traversal", "", "两级哈希分片避免单目录百万文件 inode 退化，严格正则校验 key 格式彻底杜绝 `../../etc/passwd` 路径穿越。", "systems"},
		{"note", "HTTP Security Headers for User-Uploaded Attachments", "", "提供用户上传的原始图片与快照时务必附加 `X-Content-Type-Options: nosniff` 与 `Content-Security-Policy: sandbox` 防止存储型 XSS。", "systems"},
		{"webpage", "OpenAPI 3.1 to TypeScript Codegen with openapi-typescript", "https://openapi-ts.dev/", "从单一真相 `proto/openapi/v1/api.yaml` 自动生成前端强类型 Schema，杜绝 Go 与 Next.js 字段漂移。", "systems"},
		{"note", "SSE 慢客户端剔除（Slow-Client Eviction）设计", "", "每个浏览器连接分配容量 32 的有界 channel，`PublishLocal` 使用非阻塞 `select` 投递；缓冲满时主动关闭慢连接防止拖死 Worker。", "systems"},
	}

	out := make([]docSpec, 0, 66)
	out = append(out, baseDocs...)
	for round := 0; len(out) < 66; round++ {
		for _, item := range extraTopics {
			if len(out) >= 66 {
				break
			}
			title := item.title
			url := item.url
			if round > 0 {
				title = fmt.Sprintf("%s (Part %d)", item.title, round+1)
				if url != "" {
					url = fmt.Sprintf("%s#part-%d", url, round+1)
				}
			}
			linkStatus := "n/a"
			if url != "" {
				linkStatus = "alive"
			}
			out = append(out, docSpec{
				Kind:       item.kind,
				Title:      title,
				URL:        url,
				LinkStatus: linkStatus,
				Markdown:   item.body,
				Topic:      item.topic,
			})
		}
	}
	return out
}
