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
	settings := queryLimitSettings(maxBytes)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := clickhouse.Context(r.Context(), clickhouse.WithSettings(settings))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// queryLimitSettings caps a query at maxBytes and lets its GROUP BY and
// ORDER BY spill to disk past half of it, so a large aggregation (Top IP over
// a long window reached 776 MiB in production) gets slower instead of failing
// at the cap. 26.x already spills at half the memory by default
// (max_bytes_ratio_before_external_*); 24.3 does not, hence the explicit
// thresholds. ClickHouse writes the spill under its tmp_path (the data volume).
func queryLimitSettings(maxBytes uint64) clickhouse.Settings {
	return clickhouse.Settings{
		"max_memory_usage":                   maxBytes,
		"max_bytes_before_external_group_by": maxBytes / 2,
		"max_bytes_before_external_sort":     maxBytes / 2,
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
