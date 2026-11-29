package ingest

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBilingualTokenizerAndTSQuery(t *testing.T) {
	t.Parallel()

	indexed := TokenizeBilingual("数据库连接超时 ECONNREFUSED err_connection_reset NullPointerException")
	for _, expected := range []string{
		"数据", "据库", "库连", "连接", "接超", "超时",
		"econnrefused", "err_connection_reset", "connection", "reset",
		"nullpointerexception", "pointer", "exception",
	} {
		if !strings.Contains(" "+indexed+" ", " "+expected+" ") {
			t.Fatalf("expected token %q in %q", expected, indexed)
		}
	}

	tsqZH := BuildTSQuery("数据库连接")
	if tsqZH != "数据 & 据库 & 库连 & 连接" {
		t.Fatalf("unexpected Chinese tsquery: %q", tsqZH)
	}

	// Hostile tsquery syntax characters must be cleanly stripped without panic or invalid syntax
	tsqSafe := BuildTSQuery("ECONNREFUSED & ! (foo):*'\" 数据库")
	if strings.ContainsAny(tsqSafe, "!():*'\"") {
		t.Fatalf("unsafe tsquery metacharacters leaked: %q", tsqSafe)
	}
	if !strings.Contains(tsqSafe, "econnrefused") || !strings.Contains(tsqSafe, "数据 & 据库") {
		t.Fatalf("unexpected sanitized tsquery: %q", tsqSafe)
	}
}

func TestSSRFPolicyBlocksPrivateLoopbackMetadataAndRedirects(t *testing.T) {
	t.Parallel()

	blockedIPs := []string{
		"127.0.0.1",
		"169.254.169.254",
		"10.0.0.1",
		"172.16.12.34",
		"192.168.1.100",
		"100.64.0.1",
		"0.0.0.0",
		"::1",
		"fc00::1",
		"fe80::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
	}
	for _, s := range blockedIPs {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("failed to parse test IP %s", s)
		}
		if !IsBlockedIP(ip) {
			t.Fatalf("expected IP %s to be blocked by SSRF policy", s)
		}
	}

	allowedIPs := []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111"}
	for _, s := range allowedIPs {
		if IsBlockedIP(net.ParseIP(s)) {
			t.Fatalf("expected public IP %s to be allowed", s)
		}
	}

	client := NewSSRFSafeHTTPClient(3 * time.Second)
	for _, badURL := range []string{
		"http://127.0.0.1:6379/",
		"http://169.254.169.254/latest/meta-data/",
		"http://localhost:5432/",
		"http://[::1]:8081/",
		"file:///etc/passwd",
		"gopher://127.0.0.1:6379/_INFO",
	} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, badURL, nil)
		if err != nil {
			continue
		}
		if _, err := ValidateOutboundURL(badURL); !errors.Is(err, ErrSSRFBlocked) {
			t.Fatalf("ValidateOutboundURL(%q) expected ErrSSRFBlocked, got %v", badURL, err)
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("client.Do(%q) unexpectedly succeeded", badURL)
		}
		if !errors.Is(err, ErrSSRFBlocked) && req.URL.Scheme == "http" {
			t.Fatalf("client.Do(%q) expected ErrSSRFBlocked, got %v", badURL, err)
		}
	}

	// Verify CheckRedirect rejects redirects to cloud metadata / loopback
	redirectReq, _ := http.NewRequest(http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil)
	if err := client.CheckRedirect(redirectReq, []*http.Request{redirectReq}); !errors.Is(err, ErrSSRFBlocked) {
		t.Fatalf("CheckRedirect expected ErrSSRFBlocked, got %v", err)
	}
}

func TestSingleflightCoalescesConcurrentURLFetches(t *testing.T) {
	t.Parallel()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		time.Sleep(60 * time.Millisecond)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>RecallVault Test</title></head><body><script>alert(1)</script><p>Safe Content</p></body></html>`))
	}))
	defer srv.Close()

	// Note: httptest.Server listens on 127.0.0.1, so we exercise singleflight directly via SanitizeDOM +
	// custom fetcher transport using a synthetic public host routed to srv in test only.
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}
	fetcher := NewURLFetcher(&http.Client{Transport: transport, Timeout: 5 * time.Second}, 1<<20)

	const concurrency = 12
	var wg sync.WaitGroup
	errs := make(chan error, concurrency)
	pages := make(chan FetchedPage, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			// Vary utm_source so NormalizeURL collapses all 12 URLs to the same singleflight key!
			rawURL := "http://example.com/article?utm_source=test" + string(rune('a'+idx))
			p, err := fetcher.Fetch(context.Background(), rawURL)
			if err != nil {
				errs <- err
				return
			}
			pages <- p
		}(i)
	}
	wg.Wait()
	close(errs)
	close(pages)

	for err := range errs {
		t.Fatalf("unexpected fetch error: %v", err)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected singleflight to coalesce 12 concurrent requests into 1 upstream hit, got %d", got)
	}
	for p := range pages {
		if p.Title != "RecallVault Test" {
			t.Fatalf("unexpected title: %q", p.Title)
		}
		if strings.Contains(p.SanitizedHTML, "<script") {
			t.Fatalf("XSS script tag survived sanitization: %q", p.SanitizedHTML)
		}
		if !strings.Contains(p.CleanText, "Safe Content") {
			t.Fatalf("clean text missing expected body: %q", p.CleanText)
		}
	}
}

func TestThumbnailPoolPureGoJPEGAndBookmarksParser(t *testing.T) {
	t.Parallel()

	// Create a 1200x800 PNG image
	src := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	for y := 0; y < 800; y++ {
		for x := 0; x < 1200; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 200, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, src); err != nil {
		t.Fatalf("png encode failed: %v", err)
	}

	pool := NewThumbnailPool(2)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := pool.Generate(context.Background(), bytes.NewReader(pngBuf.Bytes()), 480)
			if err != nil {
				t.Errorf("Generate failed: %v", err)
				return
			}
			if res.OriginalWidth != 1200 || res.OriginalHeight != 800 {
				t.Errorf("unexpected orig dims: %dx%d", res.OriginalWidth, res.OriginalHeight)
			}
			if res.ThumbWidth != 480 || res.ThumbHeight != 320 {
				t.Errorf("unexpected thumb dims: %dx%d", res.ThumbWidth, res.ThumbHeight)
			}
			if _, err := jpeg.DecodeConfig(bytes.NewReader(res.JPEGBytes)); err != nil {
				t.Errorf("thumbnail is not valid JPEG: %v", err)
			}
		}()
	}
	wg.Wait()

	// Bookmarks parser sanity check
	bmHTML := `<!DOCTYPE NETSCAPE-Bookmark-file-1><DL><p>
		<DT><A HREF="https://example.com/a">Alpha</A>
		<DT><A HREF="https://example.com/a">Alpha Dup</A>
		<DT><A HREF="javascript:alert(1)">Bad</A>
		<DT><A HREF="https://go.dev">Go Lang</A>
	</DL>`
	entries, err := ParseBookmarksHTML(strings.NewReader(bmHTML), 100)
	if err != nil {
		t.Fatalf("ParseBookmarksHTML error: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 deduplicated http/https bookmarks, got %d: %+v", len(entries), entries)
	}
}

func TestSingleflightCoalesces50ConcurrentHotURL(t *testing.T) {
	t.Parallel()

	var upstreamHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits.Add(1)
		time.Sleep(80 * time.Millisecond)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Hot Viral Post</title></head><body><script>evil()</script><article>RecallVault singleflight coalescing proof</article></body></html>`))
	}))
	defer srv.Close()

	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}
	fetcher := NewURLFetcher(&http.Client{Transport: transport, Timeout: 5 * time.Second}, 1<<20)

	const concurrency = 50
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, concurrency)
	pages := make(chan FetchedPage, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			// Varied tracking params + fragments collapse to the exact same singleflight key.
			rawURL := "http://example.com/hot-article?utm_source=bench" + string(rune('0'+(idx%10))) + "&utm_medium=k6#sec"
			p, err := fetcher.Fetch(context.Background(), rawURL)
			if err != nil {
				errs <- err
				return
			}
			pages <- p
		}(i)
	}
	t0 := time.Now()
	close(start)
	wg.Wait()
	elapsed := time.Since(t0)
	close(errs)
	close(pages)

	for err := range errs {
		t.Fatalf("unexpected fetch error: %v", err)
	}
	if got := upstreamHits.Load(); got != 1 {
		t.Fatalf("expected 50 concurrent hot URL fetches to trigger exactly 1 upstream origin hit, got %d", got)
	}
	count := 0
	for p := range pages {
		count++
		if p.Title != "Hot Viral Post" || strings.Contains(p.SanitizedHTML, "<script") {
			t.Fatalf("unexpected sanitized page: %+v", p)
		}
	}
	t.Logf("singleflight_50_concurrent: callers=%d upstream_hits=%d wall_ms=%d", count, upstreamHits.Load(), elapsed.Milliseconds())
}

func BenchmarkThumbnailPool(b *testing.B) {
	src := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for y := 0; y < 720; y++ {
		for x := 0; x < 1280; x++ {
			src.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 255) / 1280),
				G: uint8((y * 255) / 720),
				B: uint8((x + y) % 256),
				A: 255,
			})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, src); err != nil {
		b.Fatalf("png encode: %v", err)
	}
	rawPNG := pngBuf.Bytes()
	pool := NewThumbnailPool(4)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			res, err := pool.Generate(context.Background(), bytes.NewReader(rawPNG), DefaultThumbMaxWidth)
			if err != nil {
				b.Errorf("Generate failed: %v", err)
				return
			}
			if len(res.JPEGBytes) == 0 {
				b.Errorf("empty jpeg bytes")
				return
			}
		}
	})
}
