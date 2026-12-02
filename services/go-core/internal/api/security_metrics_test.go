package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/faleriver/recallvault/services/go-core/internal/config"
	"github.com/faleriver/recallvault/services/go-core/internal/realtime"
)

func TestMetricsEndpointAndBoundedRouteNormalization(t *testing.T) {
	t.Parallel()

	srv := NewServer(Dependencies{
		Config: config.Config{Mode: "all", TicketSecret: "test-secret"},
		Hub:    realtime.NewHub(nil, nil),
	})

	// Trigger a health check so HTTP metrics register at least one sample.
	hReq := httptest.NewRequest(http.MethodGet, "/direct/v1/health", nil)
	hRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(hRec, hReq)
	if hRec.Code != http.StatusOK {
		t.Fatalf("expected 200 health, got %d", hRec.Code)
	}

	mReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	mRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(mRec, mReq)
	if mRec.Code != http.StatusOK {
		t.Fatalf("expected 200 /metrics, got %d", mRec.Code)
	}
	body := mRec.Body.String()
	for _, want := range []string{
		"recallvault_http_requests_total",
		`route="/direct/v1/health"`,
		"recallvault_sse_active_clients 0",
		"recallvault_queue_stream_length{stream=\"dlq\"} 0",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in /metrics output:\n%s", want, body)
		}
	}

	// Verify dynamic UUIDs collapse into bounded cardinality route templates.
	cases := map[string]string{
		"/api/v1/items/550e8400-e29b-41d4-a716-446655440000":       "/api/v1/items/{id}",
		"/api/v1/items/550e8400-e29b-41d4-a716-446655440000/retry": "/api/v1/items/{id}/retry",
		"/direct/v1/blobs/abc123/thumb":                            "/direct/v1/blobs/{id}/thumb",
		"/direct/v1/blobs/abc123/raw":                              "/direct/v1/blobs/{id}/raw",
		"/api/v1/public/collections/demo-rust-notes":               "/api/v1/public/collections/{slug}",
		"/random/unmatched/path":                                   "/other",
	}
	for in, want := range cases {
		if got := normalizeMetricRoute(in); got != want {
			t.Fatalf("normalizeMetricRoute(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAuthLoginPerIPBruteForceRateLimit(t *testing.T) {
	t.Parallel()

	srv := NewServer(Dependencies{
		Config: config.Config{Mode: "all", TicketSecret: "test-secret"},
	})

	// First 10 malformed login requests from the same IP fail with 400 (not rate-limited).
	for i := 0; i < authRateLimitPerMinute; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader("{bad-json"))
		req.Header.Set("X-Forwarded-For", "203.0.113.42")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("attempt %d: expected 400, got %d", i+1, rec.Code)
		}
	}

	// 11th request from same IP MUST be blocked with 429 + Retry-After!
	blockedReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader("{bad-json"))
	blockedReq.Header.Set("X-Forwarded-For", "203.0.113.42")
	blockedRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(blockedRec, blockedReq)
	if blockedRec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 Too Many Requests on 11th attempt, got %d", blockedRec.Code)
	}
	if blockedRec.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header on 429 response")
	}

	// Different IP remains unaffected.
	otherReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader("{bad-json"))
	otherReq.Header.Set("X-Forwarded-For", "198.51.100.7")
	otherRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(otherRec, otherReq)
	if otherRec.Code != http.StatusBadRequest {
		t.Fatalf("different IP expected 400, got %d", otherRec.Code)
	}
}
