package queue

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func testRedisClient(t *testing.T) *redis.Client {
	t.Helper()
	redisURL := os.Getenv("TEST_REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379/0"
	}
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatalf("parse redis url: %v", err)
	}
	rdb := redis.NewClient(opts)
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		_ = rdb.Close()
		t.Skipf("valkey/redis unavailable: %v", err)
	}
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

func TestLuaRateLimiter(t *testing.T) {
	rdb := testRedisClient(t)
	limiter := NewRateLimiter(rdb)
	ctx := context.Background()
	key := "rl:test:" + uuid.NewString()
	t.Cleanup(func() { _ = rdb.Del(ctx, key) })

	for i := 0; i < 3; i++ {
		res, err := limiter.Allow(ctx, key, 3, 500*time.Millisecond)
		if err != nil || !res.Allowed {
			t.Fatalf("req %d expected allowed, got res=%+v err=%v", i, res, err)
		}
	}

	// 4th request inside window MUST be denied atomically
	denied, err := limiter.Allow(ctx, key, 3, 500*time.Millisecond)
	if err != nil || denied.Allowed {
		t.Fatalf("expected 4th req denied, got res=%+v err=%v", denied, err)
	}
	if denied.RetryAfter <= 0 {
		t.Fatalf("expected positive RetryAfter, got %v", denied.RetryAfter)
	}

	// After window expires, requests are allowed again
	time.Sleep(550 * time.Millisecond)
	after, err := limiter.Allow(ctx, key, 3, 500*time.Millisecond)
	if err != nil || !after.Allowed {
		t.Fatalf("expected allowed after window reset, got res=%+v err=%v", after, err)
	}
}

func TestStreamsXAutoClaimRecoversOrphanedPending(t *testing.T) {
	rdb := testRedisClient(t)
	ctx := context.Background()
	q := NewStreamsQueue(rdb)

	// Use isolated stream name for test cleanliness
	testStream := "stream:test:claim:" + uuid.NewString()[:8]
	t.Cleanup(func() { _ = rdb.Del(ctx, testStream) })

	if err := rdb.XGroupCreateMkStream(ctx, testStream, ConsumerGroup, "0").Err(); err != nil {
		t.Fatalf("create test group: %v", err)
	}

	itemID := uuid.NewString()
	if err := rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: testStream,
		Values: map[string]any{"item_id": itemID, "user_id": "u1", "priority": 1},
	}).Err(); err != nil {
		t.Fatalf("xadd: %v", err)
	}

	// Consumer A reads message and "crashes" without XACK
	readA, err := q.ReadBatch(ctx, testStream, "dead-consumer-A", 1, 200*time.Millisecond)
	if err != nil || len(readA) != 1 {
		t.Fatalf("consumer A read failed: msgs=%+v err=%v", readA, err)
	}

	time.Sleep(150 * time.Millisecond)

	// Consumer B runs XAUTOCLAIM and takes over the orphaned Pending entry
	claimed, err := q.AutoClaimStale(ctx, testStream, "healthy-consumer-B", 100*time.Millisecond, 5)
	if err != nil {
		t.Fatalf("AutoClaimStale error: %v", err)
	}
	if len(claimed) != 1 || claimed[0].ItemID != itemID {
		t.Fatalf("expected consumer B to reclaim %s, got %+v", itemID, claimed)
	}
	if err := q.Ack(ctx, testStream, claimed[0].ID); err != nil {
		t.Fatalf("ack reclaimed message: %v", err)
	}
}
