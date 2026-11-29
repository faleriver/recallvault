package realtime

import "testing"

func TestHubEvictsSlowClientWithoutBlocking(t *testing.T) {
	t.Parallel()

	hub := NewHub(nil, nil)
	slowClient, unsubSlow := hub.Subscribe("u1")
	defer unsubSlow()

	fastClient, unsubFast := hub.Subscribe("u1")
	defer unsubFast()

	// Drain fastClient asynchronously while slowClient never reads
	started := make(chan struct{})
	done := make(chan int, 1)
	go func() {
		close(started)
		count := 0
		for range fastClient.Ch {
			count++
		}
		done <- count
	}()
	<-started

	// Send more events than clientBufSize (32) -> slowClient must be evicted cleanly
	for i := 0; i < clientBufSize+5; i++ {
		hub.PublishLocal(Event{
			Type:         "item.ready",
			UserID:       "u1",
			ItemID:       "item-1",
			IngestStatus: "ready",
		})
		if i%8 == 7 {
			// Give fastClient goroutine scheduling slice while slowClient never drains
			for len(fastClient.Ch) > clientBufSize/2 {
				continue
			}
		}
	}

	if got := hub.SubscriberCount("u1"); got != 1 {
		t.Fatalf("expected slowClient evicted leaving 1 subscriber, got %d", got)
	}
	// Verify slowClient channel was closed cleanly
	drained := 0
	for range slowClient.Ch {
		drained++
	}
	if drained != clientBufSize {
		t.Fatalf("expected %d buffered events before eviction, got %d", clientBufSize, drained)
	}
	unsubFast()
	if got := <-done; got != clientBufSize+5 {
		t.Fatalf("expected fastClient to receive all %d events, got %d", clientBufSize+5, got)
	}
}
