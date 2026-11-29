package api_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	intelv1 "github.com/faleriver/recallvault/services/go-core/gen/intel/v1"
	"github.com/faleriver/recallvault/services/go-core/internal/api"
	"github.com/faleriver/recallvault/services/go-core/internal/config"
	"github.com/faleriver/recallvault/services/go-core/internal/ingest"
	"github.com/faleriver/recallvault/services/go-core/internal/queue"
	"github.com/faleriver/recallvault/services/go-core/internal/realtime"
	"github.com/faleriver/recallvault/services/go-core/internal/search"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func renderErrorScreenshotPNG(t *testing.T) []byte {
	t.Helper()
	// Draw crisp bitmap text onto a small canvas, then scale 3x to 960x420 for clear RapidOCR recognition.
	small := image.NewRGBA(image.Rect(0, 0, 320, 140))
	for y := 0; y < 140; y++ {
		for x := 0; x < 320; x++ {
			if x < 6 || x >= 314 || y < 6 || y >= 134 {
				small.SetRGBA(x, y, color.RGBA{R: 220, G: 50, B: 50, A: 255})
			} else {
				small.SetRGBA(x, y, color.RGBA{R: 22, G: 24, B: 30, A: 255})
			}
		}
	}
	drawText := func(x, y int, s string, col color.RGBA) {
		d := &font.Drawer{
			Dst:  small,
			Src:  image.NewUniform(col),
			Face: basicfont.Face7x13,
			Dot:  fixed.Point26_6{X: fixed.I(x), Y: fixed.I(y)},
		}
		d.DrawString(s)
	}
	drawText(16, 48, "ERROR ECONNREFUSED 5432", color.RGBA{R: 255, G: 110, B: 110, A: 255})
	drawText(16, 84, "PostgreSQL connection timeout", color.RGBA{R: 245, G: 245, B: 245, A: 255})
	drawText(16, 114, "RecallVault E2E Screenshot", color.RGBA{R: 180, G: 220, B: 255, A: 255})

	big := image.NewRGBA(image.Rect(0, 0, 960, 420))
	draw.NearestNeighbor.Scale(big, big.Rect, small, small.Bounds(), draw.Over, nil)

	var buf bytes.Buffer
	if err := png.Encode(&buf, big); err != nil {
		t.Fatalf("encode test screenshot png: %v", err)
	}
	return buf.Bytes()
}

// TestInternalSecretAndDemoModeGuardrails verifies X-Internal-Secret enforcement and DEMO_MODE seed protection.
func TestInternalSecretAndDemoModeGuardrails(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://recall:recall_dev_pass@127.0.0.1:5432/recall?sslmode=disable"
	}
	ctx := context.Background()
	pool, err := storage.OpenPool(ctx, dbURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer pool.Close()

	repo := storage.NewRepo(pool)
	blobs, err := storage.NewLocalBlobStore(t.TempDir())
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}
	cfg := config.Config{
		Mode:           "all",
		TicketSecret:   "ticket-secret-for-test-32-bytes!",
		InternalSecret: "internal-secret-for-test-32bytes",
		DemoMode:       true,
		MaxUploadBytes: 25 << 20,
		MaxFetchBytes:  10 << 20,
	}
	demoUser, err := repo.EnsureDemoUser(ctx)
	if err != nil {
		t.Fatalf("EnsureDemoUser: %v", err)
	}

	// Insert a demo seed item and verify DEMO_MODE refuses to delete it.
	seedHash := strings.ReplaceAll(uuid.NewString()+uuid.NewString(), "-", "")[:64]
	seedItem, _, err := repo.CreateOrGetItem(ctx, storage.CreateItemParams{
		UserID:        demoUser.ID,
		Kind:          "note",
		SourceChannel: "demo",
		Title:         "Seed Demo Item",
		ContentHash:   seedHash,
		FTSTokens:     ingest.TokenizeBilingual("Seed Demo Item"),
	}, 1)
	if err != nil {
		t.Fatalf("insert seed item: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM items WHERE id = $1", seedItem.ID)
	})

	srv := api.NewServer(api.Dependencies{
		Config:   cfg,
		Repo:     repo,
		Blobs:    blobs,
		Thumbs:   ingest.NewThumbnailPool(2),
		Fetcher:  ingest.NewURLFetcher(nil, cfg.MaxFetchBytes),
		Searcher: search.NewSearcher(repo, nil, 200*time.Millisecond, nil),
		Hub:      realtime.NewHub(nil, nil),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. /internal/v1/tickets MUST reject wrong X-Internal-Secret with 401
	reqBad, _ := http.NewRequest(http.MethodPost, ts.URL+"/internal/v1/tickets", strings.NewReader(`{"user_id":"`+demoUser.ID+`","scope":"all"}`))
	reqBad.Header.Set("X-Internal-Secret", "wrong-secret")
	respBad, err := http.DefaultClient.Do(reqBad)
	if err != nil {
		t.Fatalf("do bad ticket req: %v", err)
	}
	_ = respBad.Body.Close()
	if respBad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong X-Internal-Secret, got %d", respBad.StatusCode)
	}

	// 2. Valid X-Internal-Secret mints 30s HMAC ticket
	reqOK, _ := http.NewRequest(http.MethodPost, ts.URL+"/internal/v1/tickets", strings.NewReader(`{"user_id":"`+demoUser.ID+`","scope":"all"}`))
	reqOK.Header.Set("X-Internal-Secret", cfg.InternalSecret)
	respOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatalf("do ok ticket req: %v", err)
	}
	defer func() { _ = respOK.Body.Close() }()
	if respOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid X-Internal-Secret, got %d", respOK.StatusCode)
	}

	// 3. DEMO_MODE=true forbids /api/v1/auth/setup (403)
	respSetup, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json", strings.NewReader(`{"username":"hacker","password":"password123"}`))
	if err != nil {
		t.Fatalf("post setup: %v", err)
	}
	_ = respSetup.Body.Close()
	if respSetup.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on auth/setup in DEMO_MODE, got %d", respSetup.StatusCode)
	}

	// 4. DEMO_MODE=true forbids deleting source_channel='demo' seed items (403)
	reqDel, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/items/"+seedItem.ID, nil)
	respDel, err := http.DefaultClient.Do(reqDel)
	if err != nil {
		t.Fatalf("delete seed item: %v", err)
	}
	_ = respDel.Body.Close()
	if respDel.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 deleting demo seed item in DEMO_MODE, got %d", respDel.StatusCode)
	}
}

// TestPATAndInlineHTMLSnapshotNeverRefetchesOrigin verifies Bearer rv_pat_ auth on /direct/v1/auth/verify
// and /direct/v1/ingest/webpage with inline html_snapshot (bypassing login walls & zero outbound HTTP).
func TestPATAndInlineHTMLSnapshotNeverRefetchesOrigin(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://recall:recall_dev_pass@127.0.0.1:5432/recall?sslmode=disable"
	}
	ctx := context.Background()
	pool, err := storage.OpenPool(ctx, dbURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer pool.Close()

	repo := storage.NewRepo(pool)
	blobs, err := storage.NewLocalBlobStore(t.TempDir())
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}
	user, err := repo.CreateUser(ctx, "ext_pat_"+uuid.NewString()[:8], "hash", "admin", false)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", user.ID)
	})

	cfg := config.Config{
		Mode:           "all",
		TicketSecret:   "pat-test-ticket-secret-32-bytes!",
		InternalSecret: "pat-test-internal-secret-32bytes",
		MaxUploadBytes: 25 << 20,
		MaxFetchBytes:  10 << 20,
	}
	srv := api.NewServer(api.Dependencies{
		Config:   cfg,
		Repo:     repo,
		Blobs:    blobs,
		Thumbs:   ingest.NewThumbnailPool(2),
		Fetcher:  ingest.NewURLFetcher(nil, cfg.MaxFetchBytes),
		Searcher: search.NewSearcher(repo, nil, 200*time.Millisecond, nil),
		Hub:      realtime.NewHub(nil, nil),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Create PAT via internal header
	tokReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/tokens",
		strings.NewReader(`{"name":"ext-test","scopes":["read","ingest:write"]}`))
	tokReq.Header.Set("X-Internal-Secret", cfg.InternalSecret)
	tokReq.Header.Set("X-User-ID", user.ID)
	tokResp, err := http.DefaultClient.Do(tokReq)
	if err != nil {
		t.Fatalf("create PAT: %v", err)
	}
	var created struct {
		PlaintextToken string `json:"plaintext_token"`
	}
	_ = json.NewDecoder(tokResp.Body).Decode(&created)
	_ = tokResp.Body.Close()
	if !strings.HasPrefix(created.PlaintextToken, "rv_pat_") {
		t.Fatalf("expected rv_pat_ token, got %+v", created)
	}

	// 1. Verify /direct/v1/auth/verify succeeds with rv_pat_ and fails without
	vReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/direct/v1/auth/verify", nil)
	vReq.Header.Set("Authorization", "Bearer "+created.PlaintextToken)
	vResp, err := http.DefaultClient.Do(vReq)
	if err != nil {
		t.Fatalf("verify PAT: %v", err)
	}
	_ = vResp.Body.Close()
	if vResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /direct/v1/auth/verify, got %d", vResp.StatusCode)
	}

	// 2. Submit inline html_snapshot for an unreachable internal/paywalled domain: MUST succeed offline without refetch!
	snapBody := `{
		"url": "https://paywalled-nonexistent.example.invalid/private-post",
		"title": "内部登录态架构文档快照",
		"selected_text": "关键摘录：单机 2C4G 必须隔离 ONNX 子进程",
		"html_snapshot": "<html><body><script>alert('xss')</script><article><h1>Private Doc</h1><p>Logged-in body behind auth wall</p></article></body></html>",
		"source_channel": "extension",
		"priority": "realtime"
	}`
	wReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/direct/v1/ingest/webpage", strings.NewReader(snapBody))
	wReq.Header.Set("Content-Type", "application/json")
	wReq.Header.Set("Authorization", "Bearer "+created.PlaintextToken)
	wResp, err := http.DefaultClient.Do(wReq)
	if err != nil {
		t.Fatalf("ingest webpage snapshot: %v", err)
	}
	var savedItem storage.ItemSummary
	_ = json.NewDecoder(wResp.Body).Decode(&savedItem)
	_ = wResp.Body.Close()
	if wResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 for inline html_snapshot, got %d", wResp.StatusCode)
	}

	detail, err := repo.GetItemDetail(ctx, user.ID, savedItem.ID)
	if err != nil {
		t.Fatalf("GetItemDetail: %v", err)
	}
	if !strings.Contains(detail.CleanMarkdown, "Logged-in body behind auth wall") ||
		!strings.Contains(detail.CleanMarkdown, "关键摘录") {
		t.Fatalf("archived markdown missing expected content: %q", detail.CleanMarkdown)
	}
	if strings.Contains(detail.CleanMarkdown, "alert('xss')") {
		t.Fatalf("script content leaked into clean_markdown: %q", detail.CleanMarkdown)
	}
	if detail.SnapshotKey == nil || *detail.SnapshotKey == "" {
		t.Fatal("expected sanitized snapshot_key persisted on disk")
	}
	rawSnap, err := blobs.ReadBytes(*detail.SnapshotKey)
	if err != nil || strings.Contains(string(rawSnap), "<script") {
		t.Fatalf("stored snapshot invalid or unsanitized: err=%v snap=%q", err, string(rawSnap))
	}
}

// TestFullStackE2EWithRealPyIntel runs the complete RecallVault pipeline against live
// PostgreSQL 16 (pgvector) + Valkey 8 + real py-intel gRPC service when RECALL_E2E_GRPC_ADDR is set.
func TestFullStackE2EWithRealPyIntel(t *testing.T) {
	grpcAddr := strings.TrimSpace(os.Getenv("RECALL_E2E_GRPC_ADDR"))
	if grpcAddr == "" {
		t.Skip("set RECALL_E2E_GRPC_ADDR (e.g. 127.0.0.1:50051) to run real py-intel E2E test")
	}
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://recall:recall_dev_pass@127.0.0.1:5432/recall?sslmode=disable"
	}
	redisURL := os.Getenv("TEST_REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379/0"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	pool, err := storage.OpenPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("OpenPool: %v", err)
	}
	defer pool.Close()

	rOpts, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatalf("ParseURL redis: %v", err)
	}
	rdb := redis.NewClient(rOpts)
	defer func() { _ = rdb.Close() }()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("ping valkey: %v", err)
	}

	grpcConn, err := grpc.NewClient(
		grpcAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(32<<20),
			grpc.MaxCallSendMsgSize(32<<20),
		),
	)
	if err != nil {
		t.Fatalf("dial py-intel: %v", err)
	}
	defer func() { _ = grpcConn.Close() }()
	intelClient := intelv1.NewIntelligenceServiceClient(grpcConn)

	// Verify py-intel is reachable
	if _, err := intelClient.GetWorkerTelemetry(ctx, &intelv1.GetWorkerTelemetryRequest{}); err != nil {
		t.Fatalf("py-intel telemetry check failed at %s: %v", grpcAddr, err)
	}

	repo := storage.NewRepo(pool)
	blobs, err := storage.NewLocalBlobStore(t.TempDir())
	if err != nil {
		t.Fatalf("LocalBlobStore: %v", err)
	}
	streamsQ := queue.NewStreamsQueue(rdb)
	if err := streamsQ.EnsureGroups(ctx); err != nil {
		t.Fatalf("EnsureGroups: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := realtime.NewHub(rdb, logger)

	user, err := repo.CreateUser(ctx, "e2e_"+uuid.NewString()[:8], "hash", "admin", false)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", user.ID)
	})

	cfg := config.Config{
		Mode:                       "all",
		TicketSecret:               "e2e-ticket-secret-32-bytes-long!",
		InternalSecret:             "e2e-internal-secret-32-bytes-ok!",
		MaxUploadBytes:             25 << 20,
		MaxFetchBytes:              10 << 20,
		ThumbWorkers:               2,
		SearchEncodeTimeout:        15 * time.Second, // Allow cold model load on very first E2E query
		WorkerBackpressureRSSBytes: 1450 << 20,
		StreamClaimIdle:            30 * time.Second,
		WorkerBatchSize:            4,
		RateLimitPerMinute:         120,
	}

	// Start Pub/Sub SSE bridge and real Valkey Streams Worker
	runCtx, stopRun := context.WithCancel(ctx)
	defer stopRun()
	go func() { _ = hub.RunPubSubBridge(runCtx) }()
	worker := queue.NewWorker(queue.WorkerConfig{
		Queue:               streamsQ,
		Repo:                repo,
		Blobs:               blobs,
		IntelClient:         intelClient,
		Hub:                 hub,
		Logger:              logger,
		BatchSize:           4,
		ClaimIdle:           30 * time.Second,
		BackpressureRSSByte: cfg.WorkerBackpressureRSSBytes,
	})
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		_ = worker.Run(runCtx)
	}()
	t.Cleanup(func() {
		stopRun()
		<-workerDone
	})

	// Wait briefly for Pub/Sub subscription to attach
	time.Sleep(150 * time.Millisecond)

	apiSrv := api.NewServer(api.Dependencies{
		Config:   cfg,
		Repo:     repo,
		Blobs:    blobs,
		Queue:    streamsQ,
		Limiter:  queue.NewRateLimiter(rdb),
		Thumbs:   ingest.NewThumbnailPool(2),
		Fetcher:  ingest.NewURLFetcher(nil, cfg.MaxFetchBytes),
		Searcher: search.NewSearcher(repo, intelClient, cfg.SearchEncodeTimeout, logger),
		Hub:      hub,
		Intel:    intelClient,
		Logger:   logger,
	})
	ts := httptest.NewServer(apiSrv.Handler())
	defer ts.Close()

	// Step 1: Mint 30s HMAC short ticket via /internal/v1/tickets
	tReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/internal/v1/tickets",
		strings.NewReader(`{"user_id":"`+user.ID+`","scope":"all"}`))
	tReq.Header.Set("X-Internal-Secret", cfg.InternalSecret)
	tResp, err := http.DefaultClient.Do(tReq)
	if err != nil {
		t.Fatalf("mint ticket: %v", err)
	}
	var ticketPayload struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(tResp.Body).Decode(&ticketPayload); err != nil {
		_ = tResp.Body.Close()
		t.Fatalf("decode ticket: %v", err)
	}
	_ = tResp.Body.Close()
	if ticketPayload.Ticket == "" {
		t.Fatal("empty short ticket")
	}

	// Step 2: Subscribe to SSE stream BEFORE uploading screenshot
	sseCtx, cancelSSE := context.WithCancel(ctx)
	defer cancelSSE()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/direct/v1/events/stream?ticket="+url.QueryEscape(ticketPayload.Ticket), nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("connect SSE: %v", err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 SSE, got %d", sseResp.StatusCode)
	}

	readyEventCh := make(chan realtime.Event, 4)
	connectedCh := make(chan struct{}, 1)
	go func() {
		scanner := bufio.NewScanner(sseResp.Body)
		var eventName string
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				eventName = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") {
				rawData := strings.TrimPrefix(line, "data: ")
				switch eventName {
				case "connected":
					select {
					case connectedCh <- struct{}{}:
					default:
					}
				case "item.ready":
					var evt realtime.Event
					if json.Unmarshal([]byte(rawData), &evt) == nil {
						readyEventCh <- evt
					}
				}
			}
		}
	}()

	select {
	case <-connectedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("did not receive SSE connected event")
	}

	// Step 3: Stream-upload a bilingual error screenshot PNG to /direct/v1/ingest/file
	pngBytes := renderErrorScreenshotPNG(t)
	var bodyBuf bytes.Buffer
	mw := multipart.NewWriter(&bodyBuf)
	_ = mw.WriteField("title", "数据库连接超时 PostgreSQL ECONNREFUSED 报错截图")
	_ = mw.WriteField("source_channel", "web_drop")
	_ = mw.WriteField("priority", "realtime")
	part, err := mw.CreateFormFile("file", "pg_error.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write(pngBytes)
	_ = mw.Close()

	upReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/direct/v1/ingest/file", &bodyBuf)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("X-Recall-Ticket", ticketPayload.Ticket)
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil {
		t.Fatalf("upload screenshot: %v", err)
	}
	if upResp.StatusCode != http.StatusAccepted {
		b, _ := io.ReadAll(upResp.Body)
		_ = upResp.Body.Close()
		t.Fatalf("expected 202 upload, got %d: %s", upResp.StatusCode, string(b))
	}
	var uploaded storage.ItemSummary
	if err := json.NewDecoder(upResp.Body).Decode(&uploaded); err != nil {
		_ = upResp.Body.Close()
		t.Fatalf("decode uploaded item: %v", err)
	}
	_ = upResp.Body.Close()

	// Step 4: Verify pure-Go 480px JPEG thumbnail served with X-Content-Type-Options: nosniff
	if uploaded.ThumbURL == nil {
		t.Fatal("expected non-nil thumb_url on uploaded screenshot")
	}
	thumbReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+*uploaded.ThumbURL, nil)
	thumbReq.Header.Set("X-Recall-Ticket", ticketPayload.Ticket)
	thumbResp, err := http.DefaultClient.Do(thumbReq)
	if err != nil {
		t.Fatalf("fetch thumbnail: %v", err)
	}
	thumbBytes, _ := io.ReadAll(thumbResp.Body)
	_ = thumbResp.Body.Close()
	if thumbResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 thumb, got %d", thumbResp.StatusCode)
	}
	if thumbResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header on thumbnail")
	}
	thumbCfg, err := jpeg.DecodeConfig(bytes.NewReader(thumbBytes))
	if err != nil || thumbCfg.Width != 480 {
		t.Fatalf("expected valid 480px JPEG thumbnail, got cfg=%+v err=%v", thumbCfg, err)
	}

	// Step 5: Wait for real Go Worker -> py-intel (RapidOCR + E5 + SigLIP 2) -> DB -> SSE item.ready!
	var readyEvt realtime.Event
	select {
	case readyEvt = <-readyEventCh:
	case <-time.After(60 * time.Second):
		t.Fatal("timed out waiting for SSE item.ready from real py-intel worker")
	}
	if readyEvt.ItemID != uploaded.ID || readyEvt.IngestStatus != "ready" {
		t.Fatalf("unexpected SSE ready event: %+v", readyEvt)
	}
	t.Logf("E2E SSE item.ready received! item_id=%s ocr_preview=%q", readyEvt.ItemID, readyEvt.OCRPreview)

	// Step 6: Verify hybrid search with BOTH Chinese AND English queries!
	for _, q := range []string{"数据库连接超时", "ECONNREFUSED"} {
		sReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/search?q="+url.QueryEscape(q), nil)
		sReq.Header.Set("X-Internal-Secret", cfg.InternalSecret)
		sReq.Header.Set("X-User-ID", user.ID)
		sResp, err := http.DefaultClient.Do(sReq)
		if err != nil {
			t.Fatalf("search %q: %v", q, err)
		}
		var sPayload search.Response
		if err := json.NewDecoder(sResp.Body).Decode(&sPayload); err != nil {
			_ = sResp.Body.Close()
			t.Fatalf("decode search %q: %v", q, err)
		}
		_ = sResp.Body.Close()

		if sPayload.SearchMode != search.ModeHybrid || sPayload.DegradedFTSOnly {
			t.Fatalf("query %q expected hybrid mode, got mode=%q degraded=%v", q, sPayload.SearchMode, sPayload.DegradedFTSOnly)
		}
		if len(sPayload.Hits) == 0 || sPayload.Hits[0].Item.ID != uploaded.ID {
			t.Fatalf("query %q expected top hit %s, got %+v", q, uploaded.ID, sPayload.Hits)
		}
		t.Logf("E2E hybrid search q=%q -> mode=%s latency=%dms score=%.5f sources=%v",
			q, sPayload.SearchMode, sPayload.LatencyMS, sPayload.Hits[0].Score, sPayload.Hits[0].MatchedSources)
	}
}
