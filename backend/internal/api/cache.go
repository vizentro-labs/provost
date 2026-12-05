package api

import (
	"sync"
	"time"
)

// ttlCache memoises a computed value per key for a short TTL. Callers racing on
// a cold or expired key block on a per-key lock, so the computation runs once
// and everyone reuses the result (no thundering herd on the database).
type ttlCache struct {
	mu sync.Mutex
	m  map[string]*cacheEntry
}

type cacheEntry struct {
	mu  sync.Mutex
	val []byte
	at  time.Time
}

func newTTLCache() *ttlCache { return &ttlCache{m: map[string]*cacheEntry{}} }

func (c *ttlCache) get(key string, ttl time.Duration, fn func() ([]byte, error)) ([]byte, error) {
	c.mu.Lock()
	e := c.m[key]
	if e == nil {
		if len(c.m) > 10000 { // bound memory: one entry per workspace is the norm
			c.m = map[string]*cacheEntry{}
		}
		e = &cacheEntry{}
		c.m[key] = e
	}
	c.mu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.val != nil && time.Since(e.at) < ttl {
		return e.val, nil
	}
	v, err := fn()
	if err != nil {
		return nil, err
	}
	e.val, e.at = v, time.Now()
	return v, nil
}
