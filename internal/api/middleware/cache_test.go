package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestCacheIsBounded: the cache key is the caller-controlled request URI, so a
// client walking distinct query strings must not be able to grow the map (or
// the retained bytes) without limit.
func TestCacheIsBounded(t *testing.T) {
	body := make([]byte, 1024)
	h := Cache(time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))

	for i := 0; i < maxCacheEntries*3; i++ {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/overview?nonce=%d", i), nil)
		h.ServeHTTP(httptest.NewRecorder(), req)
	}

	// The middleware owns its cache, so reach it through a fresh request that
	// must miss: the first URI inserted has long been evicted.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/overview?nonce=0", nil))
	if got := rec.Header().Get("X-Cache"); got == "HIT" {
		t.Fatalf("oldest entry survived %d insertions; LRU eviction is not working", maxCacheEntries*3)
	}
}

// TestCacheWithEntryLimit: a response above the 4 MiB default is never cached
// by Cache, and is by CacheWithEntryLimit with a larger cap (the top-AS
// IPv4 / IPv6 series route answers ~6–8 MiB).
func TestCacheWithEntryLimit(t *testing.T) {
	body := make([]byte, maxCacheEntryBytes+1<<20)
	serve := func(mw func(http.Handler) http.Handler) string {
		h := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(body)
		}))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/top/as/traffic/ip-version", nil))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/top/as/traffic/ip-version", nil))
		return rec.Header().Get("X-Cache")
	}
	if got := serve(Cache(time.Minute)); got == "HIT" {
		t.Errorf("Cache stored a %d-byte response, above its %d-byte entry cap", len(body), maxCacheEntryBytes)
	}
	if got := serve(CacheWithEntryLimit(time.Minute, 32<<20)); got != "HIT" {
		t.Errorf("CacheWithEntryLimit(32 MiB) did not store a %d-byte response", len(body))
	}
}

// TestCacheIgnoresClientNoCache: a client header must not force the heavy
// query behind a cached GET to run again.
func TestCacheIgnoresClientNoCache(t *testing.T) {
	calls := 0
	h := Cache(time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/top/as?period=30d", nil))
	for _, v := range []string{"no-cache", "no-store", "max-age=0"} {
		req := httptest.NewRequest(http.MethodGet, "/top/as?period=30d", nil)
		req.Header.Set("Cache-Control", v)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Header().Get("X-Cache") != "HIT" {
			t.Errorf("Cache-Control: %s bypassed the cache", v)
		}
	}
	if calls != 1 {
		t.Errorf("handler ran %d times, want 1", calls)
	}
}

// TestResponseCacheEvictsAndAccounts covers the LRU bookkeeping directly:
// byte accounting must not drift and expired entries must be swept.
func TestResponseCacheEvictsAndAccounts(t *testing.T) {
	c := newResponseCache()
	now := time.Now()

	for i := 0; i < maxCacheEntries+10; i++ {
		c.put(&cacheEntry{
			key:       fmt.Sprintf("k%d", i),
			body:      make([]byte, 100),
			status:    200,
			expiresAt: now.Add(time.Minute),
		})
	}
	if c.lru.Len() != maxCacheEntries || len(c.entries) != maxCacheEntries {
		t.Fatalf("entries = (%d list, %d map), want %d", c.lru.Len(), len(c.entries), maxCacheEntries)
	}
	if want := maxCacheEntries * 100; c.bytes != want {
		t.Fatalf("bytes = %d, want %d", c.bytes, want)
	}

	// Re-inserting an existing key must replace, not double-count.
	before := c.bytes
	c.put(&cacheEntry{key: "k20", body: make([]byte, 100), status: 200, expiresAt: now.Add(time.Minute)})
	if c.bytes != before {
		t.Fatalf("bytes = %d after replace, want %d", c.bytes, before)
	}

	c.sweep(now.Add(2 * time.Minute))
	if c.lru.Len() != 0 || len(c.entries) != 0 || c.bytes != 0 {
		t.Fatalf("after sweep: %d list, %d map, %d bytes; want all zero", c.lru.Len(), len(c.entries), c.bytes)
	}
}

// TestCacheSkipsOversizedResponses: a single huge body must not be allowed to
// evict the entire working set.
func TestCacheSkipsOversizedResponses(t *testing.T) {
	c := newResponseCache()
	c.put(&cacheEntry{
		key:       "huge",
		body:      make([]byte, maxCacheEntryBytes+1),
		status:    200,
		expiresAt: time.Now().Add(time.Minute),
	})
	if _, ok := c.get("huge"); ok {
		t.Fatal("oversized response was cached")
	}
}
