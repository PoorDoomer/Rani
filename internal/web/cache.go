package web

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
)

// PageCache stores pre-rendered HTML snapshots with ETags for hot read paths.
// Cached bodies contain CSRFPlaceholder where a per-visitor CSRF token belongs;
// only anonymous responses (no member/staff cookie, no flash) are cached.
type PageCache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	body  []byte
	etag  string
	count int
}

func NewPageCache() *PageCache {
	return &PageCache{entries: make(map[string]cacheEntry)}
}

func (c *PageCache) Get(key string) ([]byte, string, bool) {
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		return nil, "", false
	}
	return e.body, e.etag, true
}

func (c *PageCache) Put(key string, body []byte) {
	sum := sha256.Sum256(body)
	c.mu.Lock()
	c.entries[key] = cacheEntry{body: body, etag: `"` + hex.EncodeToString(sum[:12]) + `"`}
	c.mu.Unlock()
}

func (c *PageCache) Clear() {
	c.mu.Lock()
	c.entries = make(map[string]cacheEntry)
	c.mu.Unlock()
}
