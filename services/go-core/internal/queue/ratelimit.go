// Package queue implements Valkey Streams dual-priority ingestion, XAUTOCLAIM recovery, DLQ, and Lua rate limiting.
package queue

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Atomic sliding-window counter rate limiter executed inside Valkey via Lua.
// KEYS[1] = rate limit key, ARGV[1] = max requests, ARGV[2] = window milliseconds.
// Returns {allowed (1|0), remaining, retry_after_ms}.
var rateLimitLua = redis.NewScript(`
local key = KEYS[1]
local limit = tonumber(ARGV[1])
local window_ms = tonumber(ARGV[2])

local current = redis.call("INCR", key)
if current == 1 then
    redis.call("PEXPIRE", key, window_ms)
end

local ttl = redis.call("PTTL", key)
if ttl < 0 then
    redis.call("PEXPIRE", key, window_ms)
    ttl = window_ms
end

if current > limit then
    return {0, 0, ttl}
end

return {1, limit - current, 0}
`)

// RateLimitResult summarizes a single atomic Lua rate-limit decision.
type RateLimitResult struct {
	Allowed    bool
	Remaining  int64
	RetryAfter time.Duration
}

// RateLimiter enforces per-key request ceilings using an atomic Redis/Valkey Lua script.
type RateLimiter struct {
	rdb *redis.Client
}

// NewRateLimiter creates a Valkey-backed Lua rate limiter.
func NewRateLimiter(rdb *redis.Client) *RateLimiter {
	return &RateLimiter{rdb: rdb}
}

// Allow checks and increments the request counter for key atomically.
func (l *RateLimiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (RateLimitResult, error) {
	if l == nil || l.rdb == nil || limit <= 0 {
		return RateLimitResult{Allowed: true, Remaining: int64(limit)}, nil
	}
	res, err := rateLimitLua.Run(ctx, l.rdb, []string{key}, limit, window.Milliseconds()).Int64Slice()
	if err != nil {
		return RateLimitResult{}, fmt.Errorf("run rate limit lua: %w", err)
	}
	if len(res) != 3 {
		return RateLimitResult{}, fmt.Errorf("unexpected rate limit lua result len=%d", len(res))
	}
	return RateLimitResult{
		Allowed:    res[0] == 1,
		Remaining:  res[1],
		RetryAfter: time.Duration(res[2]) * time.Millisecond,
	}, nil
}
