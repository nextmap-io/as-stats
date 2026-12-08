package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
)

// QueryMemoryLimit caps the memory of every ClickHouse query a request runs
// (max_memory_usage, bytes). It applies to API reads only: the collector, the
// alert engine and retention share the store code but never this context.
// The request context carries the setting; a handler that sets its own
// per-query settings (clickhouse.WithSettings replaces the map) runs that one
// query without it.
func QueryMemoryLimit(maxBytes uint64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := clickhouse.Context(r.Context(), clickhouse.WithSettings(clickhouse.Settings{
				"max_memory_usage": maxBytes,
			}))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// Concurrency bounds how many requests of a route group run at once: the
// routes that scan raw flows (flows_raw / flows_log) are each capped by
// QueryMemoryLimit, and this bounds how many of them can hold that much at
// the same time, so API reads cannot starve the collector's inserts. A
// request waits up to wait for a slot, then gets 503.
func Concurrency(n int, wait time.Duration) func(http.Handler) http.Handler {
	if n <= 0 {
		return func(next http.Handler) http.Handler { return next }
	}
	slots := make(chan struct{}, n)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), wait)
			defer cancel()
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "5")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "too many heavy queries running; retry in a few seconds"})
				return
			}
			defer func() { <-slots }()
			next.ServeHTTP(w, r)
		})
	}
}
