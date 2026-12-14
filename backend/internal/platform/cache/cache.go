// Package cache wraps Redis for derived, disposable data: availability read models, hold-expiry
// mirrors, and rate-limit counters. PostgreSQL stays authoritative; every method degrades to a
// no-op (or to an in-process fallback for rate limiting) when Redis is absent or failing, so a
// Redis outage can never release inventory or confirm a booking.
package cache

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Cache is safe for concurrent use. A nil *redis.Client disables Redis features.
type Cache struct {
	rdb *redis.Client

	mu    sync.Mutex
	local map[string]*window

	// Circuit breaker: after a Redis error, skip Redis until downUntil.
	downMu    sync.Mutex
	downUntil time.Time
}

const breakFor = 5 * time.Second

func (c *Cache) up() bool {
	if c == nil || c.rdb == nil {
		return false
	}
	c.downMu.Lock()
	defer c.downMu.Unlock()
	return time.Now().After(c.downUntil)
}

func (c *Cache) trip(err error) {
	c.downMu.Lock()
	c.downUntil = time.Now().Add(breakFor)
	c.downMu.Unlock()
	slog.Warn("redis unavailable; bypassing cache", "err", err, "for", breakFor.String())
}

type window struct {
	count int
	reset time.Time
}

// New connects to url; an empty url yields a cache with Redis disabled.
func New(url string) (*Cache, error) {
	c := &Cache{local: map[string]*window{}}
	if url == "" {
		return c, nil
	}
	opt, err := redis.ParseURL(url)
	if err != nil {
		return nil, err
	}
	opt.DialTimeout, opt.ReadTimeout, opt.WriteTimeout = 500*time.Millisecond, 300*time.Millisecond, 300*time.Millisecond
	opt.MaxRetries = 0
	c.rdb = redis.NewClient(opt)
	return c, nil
}

// Enabled reports whether Redis is configured.
func (c *Cache) Enabled() bool { return c != nil && c.rdb != nil }

// Ping checks Redis connectivity (readiness).
func (c *Cache) Ping(ctx context.Context) error {
	if !c.Enabled() {
		return nil
	}
	return c.rdb.Ping(ctx).Err()
}

// Close releases the client.
func (c *Cache) Close() {
	if c.Enabled() {
		_ = c.rdb.Close()
	}
}

// Get returns a cached value; ok is false on miss or error.
func (c *Cache) Get(ctx context.Context, key string) ([]byte, bool) {
	if !c.up() {
		return nil, false
	}
	b, err := c.rdb.Get(ctx, key).Bytes()
	if err != nil {
		if err != redis.Nil {
			c.trip(err)
		}
		return nil, false
	}
	return b, true
}

// Set stores a value with a TTL, ignoring errors.
func (c *Cache) Set(ctx context.Context, key string, val []byte, ttl time.Duration) {
	if !c.up() {
		return
	}
	if err := c.rdb.Set(ctx, key, val, ttl).Err(); err != nil {
		c.trip(err)
	}
}

// Version returns a per-scope generation counter used to namespace cached read models.
func (c *Cache) Version(ctx context.Context, scope string) (int64, bool) {
	if !c.up() {
		return 0, false
	}
	v, err := c.rdb.Get(ctx, "ver:"+scope).Int64()
	if err == redis.Nil {
		return 0, true
	}
	if err != nil {
		c.trip(err)
		return 0, false
	}
	return v, true
}

// Bump invalidates every read model in a scope by advancing its generation counter.
// Cached entries also expire on their own TTL, so a missed bump during an outage only delays
// invalidation by that TTL; checkout always revalidates against PostgreSQL.
func (c *Cache) Bump(ctx context.Context, scope string) {
	if !c.up() {
		return
	}
	if err := c.rdb.Incr(ctx, "ver:"+scope).Err(); err != nil {
		c.trip(err)
	}
}

// MirrorHold records a hold's expiry so dashboards can show live holds; informational only.
func (c *Cache) MirrorHold(ctx context.Context, holdID string, expiresAt time.Time) {
	if ttl := time.Until(expiresAt); ttl > 0 {
		c.Set(ctx, "hold:"+holdID, []byte(expiresAt.UTC().Format(time.RFC3339)), ttl)
	}
}

// Allow implements a fixed-window rate limit: at most limit events per window per key.
// Redis is used when available so the limit holds across API replicas.
func (c *Cache) Allow(ctx context.Context, key string, limit int, win time.Duration) bool {
	if c.up() {
		k := "rl:" + key
		pipe := c.rdb.TxPipeline()
		incr := pipe.Incr(ctx, k)
		pipe.ExpireNX(ctx, k, win)
		_, err := pipe.Exec(ctx)
		if err == nil {
			return incr.Val() <= int64(limit)
		}
		c.trip(err) // fall back to the in-process limiter
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	w := c.local[key]
	if w == nil || now.After(w.reset) {
		w = &window{reset: now.Add(win)}
		c.local[key] = w
	}
	w.count++
	if len(c.local) > 100000 {
		c.local = map[string]*window{}
	}
	return w.count <= limit
}
