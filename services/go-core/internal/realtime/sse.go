// Package realtime implements RecallVault's SSE fan-out hub with slow-client eviction and Valkey Pub/Sub bridging.
package realtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"

	"github.com/redis/go-redis/v9"
)

const (
	pubsubChannel = "rv:events:sse"
	clientBufSize = 32
)

// Event represents a real-time server-sent notification pushed to a user's open tabs.
type Event struct {
	Type         string `json:"type"` // "item.created" | "item.processing" | "item.ready" | "item.failed" | "item.link_status" | "clusters.updated"
	UserID       string `json:"user_id"`
	ItemID       string `json:"item_id,omitempty"`
	IngestStatus string `json:"ingest_status,omitempty"`
	LinkStatus   string `json:"link_status,omitempty"`
	ClusterCount int    `json:"cluster_count,omitempty"`
	OCRPreview   string `json:"ocr_preview,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// Client represents a subscribed SSE connection.
type Client struct {
	UserID string
	Ch     chan Event
	close  sync.Once
}

func (c *Client) closeChan() {
	c.close.Do(func() {
		close(c.Ch)
	})
}

// Hub manages per-user SSE subscribers with slow-client eviction and optional Valkey Pub/Sub relay.
type Hub struct {
	mu      sync.RWMutex
	clients map[string]map[*Client]struct{}
	rdb     *redis.Client
	logger  *slog.Logger
}

// NewHub initializes a real-time SSE hub. If rdb is non-nil, Publish broadcasts across replicas via Pub/Sub.
func NewHub(rdb *redis.Client, logger *slog.Logger) *Hub {
	if logger == nil {
		logger = slog.Default()
	}
	return &Hub{
		clients: make(map[string]map[*Client]struct{}),
		rdb:     rdb,
		logger:  logger,
	}
}

// Subscribe registers a new SSE listener for userID and returns the client plus an unsubscribe func.
func (h *Hub) Subscribe(userID string) (*Client, func()) {
	c := &Client{
		UserID: userID,
		Ch:     make(chan Event, clientBufSize),
	}
	h.mu.Lock()
	if h.clients[userID] == nil {
		h.clients[userID] = make(map[*Client]struct{})
	}
	h.clients[userID][c] = struct{}{}
	h.mu.Unlock()

	return c, func() {
		h.unsubscribe(c)
	}
}

func (h *Hub) unsubscribe(c *Client) {
	h.mu.Lock()
	if subs, ok := h.clients[c.UserID]; ok {
		delete(subs, c)
		if len(subs) == 0 {
			delete(h.clients, c.UserID)
		}
	}
	h.mu.Unlock()
	c.closeChan()
}

// PublishLocal delivers an event to all in-process SSE subscribers, evicting slow clients whose buffers are full.
func (h *Hub) PublishLocal(evt Event) {
	h.mu.RLock()
	subsMap := h.clients[evt.UserID]
	if len(subsMap) == 0 {
		h.mu.RUnlock()
		return
	}
	subs := make([]*Client, 0, len(subsMap))
	for c := range subsMap {
		subs = append(subs, c)
	}
	h.mu.RUnlock()

	var slow []*Client
	for _, c := range subs {
		select {
		case c.Ch <- evt:
		default:
			slow = append(slow, c)
		}
	}

	for _, c := range slow {
		h.logger.Warn("evicting slow SSE client", "user_id", c.UserID)
		h.unsubscribe(c)
	}
}

// Publish emits an event locally (when no Redis Pub/Sub bridge is attached) or via Valkey Pub/Sub
// so both --mode=all and cluster-split --mode=gateway/worker receive real-time SSE updates.
func (h *Hub) Publish(ctx context.Context, evt Event) {
	if h.rdb == nil {
		h.PublishLocal(evt)
		return
	}
	raw, err := json.Marshal(evt)
	if err != nil {
		h.logger.Error("marshal SSE event", "error", err)
		return
	}
	if err := h.rdb.Publish(ctx, pubsubChannel, raw).Err(); err != nil {
		h.logger.Warn("valkey pubsub publish failed, falling back to local fan-out", "error", err)
		h.PublishLocal(evt)
	}
}

// RunPubSubBridge subscribes to Valkey Pub/Sub and fans events out to connected SSE clients until ctx closes.
func (h *Hub) RunPubSubBridge(ctx context.Context) error {
	if h.rdb == nil {
		return nil
	}
	sub := h.rdb.Subscribe(ctx, pubsubChannel)
	defer func() { _ = sub.Close() }()

	if _, err := sub.Receive(ctx); err != nil {
		return fmt.Errorf("subscribe valkey pubsub: %w", err)
	}

	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-ch:
			if !ok {
				return nil
			}
			var evt Event
			if err := json.Unmarshal([]byte(msg.Payload), &evt); err != nil {
				h.logger.Warn("invalid SSE pubsub payload", "error", err)
				continue
			}
			h.PublishLocal(evt)
		}
	}
}

// SubscriberCount returns the number of active SSE subscribers for userID (used in tests/telemetry).
func (h *Hub) SubscriberCount(userID string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients[userID])
}

// ActiveClients returns total active SSE subscribers across all users for Prometheus metrics.
func (h *Hub) ActiveClients() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	total := 0
	for _, subs := range h.clients {
		total += len(subs)
	}
	return total
}
