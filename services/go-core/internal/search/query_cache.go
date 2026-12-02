package search

import (
	"container/list"
	"strings"
	"sync"
	"time"
)

const (
	defaultQueryCacheCapacity = 256
	defaultQueryCacheTTL      = 5 * time.Minute
)

type cachedQueryVectors struct {
	key       string
	textVec   []float32
	imageVec  []float32
	expiresAt time.Time
}

// queryEmbeddingCache is a bounded concurrency-safe LRU+TTL cache for py-intel EncodeQuery outputs.
// Repeated Cmd+K queries bypass CPU ONNX inference (~195ms -> <15ms) while capping RAM strictly.
type queryEmbeddingCache struct {
	mu       sync.Mutex
	capacity int
	ttl      time.Duration
	now      func() time.Time
	ll       *list.List
	entries  map[string]*list.Element
}

func newQueryEmbeddingCache(capacity int, ttl time.Duration) *queryEmbeddingCache {
	if capacity <= 0 {
		capacity = defaultQueryCacheCapacity
	}
	if ttl <= 0 {
		ttl = defaultQueryCacheTTL
	}
	return &queryEmbeddingCache{
		capacity: capacity,
		ttl:      ttl,
		now:      time.Now,
		ll:       list.New(),
		entries:  make(map[string]*list.Element, capacity),
	}
}

func normalizeCacheKey(rawQuery string) string {
	return strings.ToLower(strings.TrimSpace(rawQuery))
}

func (c *queryEmbeddingCache) Get(rawQuery string) ([]float32, []float32, bool) {
	key := normalizeCacheKey(rawQuery)
	if key == "" {
		return nil, nil, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	elem, ok := c.entries[key]
	if !ok {
		return nil, nil, false
	}
	item := elem.Value.(*cachedQueryVectors)
	if c.now().After(item.expiresAt) {
		c.ll.Remove(elem)
		delete(c.entries, key)
		return nil, nil, false
	}
	c.ll.MoveToFront(elem)
	return item.textVec, item.imageVec, true
}

func (c *queryEmbeddingCache) Put(rawQuery string, textVec, imageVec []float32) {
	key := normalizeCacheKey(rawQuery)
	if key == "" || (len(textVec) == 0 && len(imageVec) == 0) {
		return
	}

	// Copy slices so callers cannot mutate cached vectors concurrently.
	tv := append([]float32(nil), textVec...)
	iv := append([]float32(nil), imageVec...)

	c.mu.Lock()
	defer c.mu.Unlock()

	exp := c.now().Add(c.ttl)
	if elem, ok := c.entries[key]; ok {
		item := elem.Value.(*cachedQueryVectors)
		item.textVec = tv
		item.imageVec = iv
		item.expiresAt = exp
		c.ll.MoveToFront(elem)
		return
	}

	elem := c.ll.PushFront(&cachedQueryVectors{
		key:       key,
		textVec:   tv,
		imageVec:  iv,
		expiresAt: exp,
	})
	c.entries[key] = elem

	for c.ll.Len() > c.capacity {
		back := c.ll.Back()
		if back == nil {
			break
		}
		evicted := back.Value.(*cachedQueryVectors)
		c.ll.Remove(back)
		delete(c.entries, evicted.key)
	}
}

func (c *queryEmbeddingCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
