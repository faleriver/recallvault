package linkcheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/faleriver/recallvault/services/go-core/internal/realtime"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
)

type fakeLinkStore struct {
	mu      sync.Mutex
	due     []storage.LinkCheckCandidate
	updates map[string]struct {
		status   string
		failures int
	}
}

func (f *fakeLinkStore) ListDueLinkChecks(_ context.Context, _ time.Duration, _ int) ([]storage.LinkCheckCandidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]storage.LinkCheckCandidate, len(f.due))
	copy(out, f.due)
	return out, nil
}

func (f *fakeLinkStore) UpdateLinkCheckResult(_ context.Context, itemID, newStatus string, failures int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updates == nil {
		f.updates = make(map[string]struct {
			status   string
			failures int
		})
	}
	f.updates[itemID] = struct {
		status   string
		failures int
	}{status: newStatus, failures: failures}
	for i := range f.due {
		if f.due[i].ID == itemID {
			f.due[i].LinkStatus = newStatus
			f.due[i].LinkCheckFailures = failures
		}
	}
	return nil
}

func TestClassifyHTTPStatusAntiFalsePositiveRules(t *testing.T) {
	t.Parallel()

	// 200 -> alive, failures reset to 0
	out := ClassifyHTTPStatus("unreachable", 3, http.StatusOK, false, 2)
	if out.NewStatus != "alive" || out.NewFailures != 0 {
		t.Fatalf("200 expected alive/0, got %+v", out)
	}

	// 403 anti-bot -> NEVER dead_404; preserves alive
	out = ClassifyHTTPStatus("alive", 0, http.StatusForbidden, false, 2)
	if out.NewStatus != "alive" || !out.AntiBot || out.NewFailures != 0 {
		t.Fatalf("403 anti-bot must preserve alive, got %+v", out)
	}

	// 429 rate-limit -> NEVER dead_404; preserves alive
	out = ClassifyHTTPStatus("alive", 1, http.StatusTooManyRequests, false, 2)
	if out.NewStatus != "alive" || !out.AntiBot || out.NewFailures != 1 {
		t.Fatalf("429 must preserve alive without dead_404, got %+v", out)
	}

	// First 404 -> unreachable (pending confirmation), NOT dead_404 yet
	out = ClassifyHTTPStatus("alive", 0, http.StatusNotFound, false, 2)
	if out.NewStatus != "unreachable" || out.NewFailures != 1 {
		t.Fatalf("first 404 expected unreachable/1, got %+v", out)
	}

	// Second consecutive 404 -> confirmed dead_404
	out = ClassifyHTTPStatus("unreachable", 1, http.StatusNotFound, false, 2)
	if out.NewStatus != "dead_404" || out.NewFailures != 2 {
		t.Fatalf("second 404 expected dead_404/2, got %+v", out)
	}

	// 503 transient server error -> unreachable, NEVER dead_404 even after many retries
	out = ClassifyHTTPStatus("unreachable", 5, http.StatusServiceUnavailable, false, 2)
	if out.NewStatus != "unreachable" || out.NewFailures != 6 {
		t.Fatalf("503 expected unreachable/6, got %+v", out)
	}
}

func TestCheckerHEADFallbackConsecutive404SSEAndDomainSpacing(t *testing.T) {
	t.Parallel()

	var getHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok-head":
			w.WriteHeader(http.StatusOK)
		case "/head-405-get-ok":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			getHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("alive body"))
		case "/head-501-get-404":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusNotImplemented)
				return
			}
			getHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		case "/cloudflare-403":
			w.WriteHeader(http.StatusForbidden)
		case "/ratelimit-429":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/server-503":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := &fakeLinkStore{
		due: []storage.LinkCheckCandidate{
			{ID: "i-ok", UserID: "u1", OriginalURL: srv.URL + "/ok-head", LinkStatus: "n/a", IngestStatus: "ready"},
			{ID: "i-405", UserID: "u1", OriginalURL: srv.URL + "/head-405-get-ok", LinkStatus: "n/a", IngestStatus: "ready"},
			{ID: "i-404", UserID: "u1", OriginalURL: srv.URL + "/head-501-get-404", LinkStatus: "alive", IngestStatus: "ready"},
			{ID: "i-403", UserID: "u1", OriginalURL: srv.URL + "/cloudflare-403", LinkStatus: "alive", IngestStatus: "ready"},
			{ID: "i-429", UserID: "u1", OriginalURL: srv.URL + "/ratelimit-429", LinkStatus: "alive", IngestStatus: "ready"},
			{ID: "i-503", UserID: "u1", OriginalURL: srv.URL + "/server-503", LinkStatus: "alive", IngestStatus: "ready"},
		},
	}

	hub := realtime.NewHub(nil, nil)
	sub, unsub := hub.Subscribe("u1")
	defer unsub()

	checker := NewChecker(Config{
		Store:            store,
		Hub:              hub,
		HTTPClient:       srv.Client(),
		DomainMinGap:     15 * time.Millisecond,
		ConfirmThreshold: 2,
		SkipSSRFValidate: true, // localhost httptest server only
	})

	start := time.Now()
	checked, err := checker.RunOnce(context.Background())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	if checked != 6 {
		t.Fatalf("expected 6 checked items, got %d", checked)
	}
	// 6 hits against same host with 15ms domain spacing should take at least ~60ms
	if elapsed < 50*time.Millisecond {
		t.Fatalf("expected per-domain polite spacing >=50ms, elapsed=%v", elapsed)
	}
	if getHits.Load() < 2 {
		t.Fatalf("expected HEAD->GET fallback on 405 and 501, got %d GETs", getHits.Load())
	}

	store.mu.Lock()
	if store.updates["i-ok"].status != "alive" {
		t.Fatalf("i-ok expected alive, got %+v", store.updates["i-ok"])
	}
	if store.updates["i-405"].status != "alive" {
		t.Fatalf("i-405 expected alive after GET fallback, got %+v", store.updates["i-405"])
	}
	if store.updates["i-404"].status != "unreachable" || store.updates["i-404"].failures != 1 {
		t.Fatalf("i-404 first pass expected unreachable/1, got %+v", store.updates["i-404"])
	}
	if store.updates["i-403"].status != "alive" {
		t.Fatalf("i-403 anti-bot must remain alive, got %+v", store.updates["i-403"])
	}
	if store.updates["i-429"].status != "alive" {
		t.Fatalf("i-429 rate-limit must remain alive, got %+v", store.updates["i-429"])
	}
	if store.updates["i-503"].status != "unreachable" {
		t.Fatalf("i-503 expected unreachable, got %+v", store.updates["i-503"])
	}
	store.mu.Unlock()

	// Drain initial SSE events
drainLoop:
	for {
		select {
		case <-sub.Ch:
		default:
			break drainLoop
		}
	}

	// Second sweep confirms consecutive 404 -> transitions to dead_404 AND broadcasts SSE item.link_status!
	if _, err := checker.RunOnce(context.Background()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}
	store.mu.Lock()
	got404 := store.updates["i-404"]
	got503 := store.updates["i-503"]
	store.mu.Unlock()

	if got404.status != "dead_404" || got404.failures != 2 {
		t.Fatalf("i-404 second pass expected dead_404/2, got %+v", got404)
	}
	if got503.status != "unreachable" {
		t.Fatalf("i-503 must remain unreachable (NEVER dead_404), got %+v", got503)
	}

	seenDeadSSE := false
	timeout := time.After(time.Second)
	for !seenDeadSSE {
		select {
		case evt := <-sub.Ch:
			if evt.Type == "item.link_status" && evt.ItemID == "i-404" && evt.LinkStatus == "dead_404" {
				seenDeadSSE = true
			}
		case <-timeout:
			t.Fatal("expected SSE item.link_status dead_404 event for i-404")
		}
	}
}

func TestCheckerEnforcesSSRFBlocksPrivateAndMetadataIPs(t *testing.T) {
	t.Parallel()

	// Default Checker enforces full SSRF protection (SkipSSRFValidate=false)
	checker := NewChecker(Config{
		Store: &fakeLinkStore{},
	})

	for _, blockedURL := range []string{
		"http://127.0.0.1:8080/internal",
		"http://169.254.169.254/latest/meta-data/",
		"http://192.168.1.1/admin",
		"file:///etc/passwd",
	} {
		out := checker.CheckCandidate(context.Background(), storage.LinkCheckCandidate{
			ID:          "ssrf-test",
			OriginalURL: blockedURL,
			LinkStatus:  "alive",
		})
		if !out.SSRFBlocked {
			t.Fatalf("expected SSRF block for %q, got %+v", blockedURL, out)
		}
		if out.NewStatus == "dead_404" {
			t.Fatalf("SSRF-blocked URL %q must never be falsely marked dead_404", blockedURL)
		}
	}
}
