package metrics

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRegistryConcurrencyAndPrometheusOutput(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				reg.ObserveHTTP("/api/v1/search", "GET", "2xx", 18*time.Millisecond)
				reg.ObserveSearch("hybrid", j%2 == 0, 12*time.Millisecond)
				reg.IncIngest("screenshot", false)
				reg.IncAuthLogin("ok")
			}
		}()
	}
	wg.Wait()

	var buf bytes.Buffer
	reg.WritePrometheus(&buf, LiveGauges{
		SSEActiveClients:  3,
		StreamRealtimeLen: 2,
		StreamBulkLen:     5,
		StreamDLQLen:      0,
		QueryCacheEntries: 42,
	})
	out := buf.String()
	for _, want := range []string{
		`recallvault_http_requests_total{route="/api/v1/search",method="GET",status="2xx"} 200`,
		`recallvault_search_requests_total{mode="hybrid",cache="hit"} 104`,
		`recallvault_search_requests_total{mode="hybrid",cache="miss"} 96`,
		`recallvault_ingest_items_total{kind="screenshot",deduplicated="false"} 200`,
		`recallvault_auth_login_attempts_total{outcome="ok"} 200`,
		`recallvault_sse_active_clients 3`,
		`recallvault_query_cache_entries 42`,
		`recallvault_queue_stream_length{stream="bulk"} 5`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing expected Prometheus line %q in:\n%s", want, out)
		}
	}
}
