package store

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/nextmap-io/as-stats/internal/config"
)

// TestPerfTopASTrafficByIPVersion times TopASTrafficByIPVersion (ranking +
// series) over 1 h (flows_raw), 24 h and 7 d (traffic_by_as) on the dataset of
// testdata/top_as_perf_seed.sql. Opt-in, never in CI:
//
//	ASSTATS_PERF_CLICKHOUSE=127.0.0.1:9000 go test ./internal/store -run PerfTopAS -v
func TestPerfTopASTrafficByIPVersion(t *testing.T) {
	addr := os.Getenv("ASSTATS_PERF_CLICKHOUSE")
	if addr == "" {
		t.Skip("ASSTATS_PERF_CLICKHOUSE not set")
	}
	s, err := NewClickHouseStore(config.ClickHouseConfig{Addr: addr, Database: "asstats", User: "default"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	now := time.Now().UTC()
	for _, w := range []struct {
		name string
		span time.Duration
	}{{"1h", time.Hour}, {"24h", 24 * time.Hour}, {"7d", 7 * 24 * time.Hour}} {
		p := QueryParams{From: now.Add(-w.span), To: now, ExcludeAS: 64496, Limit: 50}
		var runs []time.Duration
		var points, series, body int
		for range 5 {
			start := time.Now()
			res, _, _, err := s.TopASTrafficByIPVersion(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			runs = append(runs, time.Since(start))
			// Uncompressed JSON size of the data (what the response cache holds).
			b, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			body = len(b)
			points, series = 0, 0
			for _, r := range res {
				for _, ls := range append(append(r.SeriesV4[:0:0], r.SeriesV4...), r.SeriesV6...) {
					series++
					points += len(ls.Points)
				}
			}
		}
		first := runs[0]
		sort.Slice(runs, func(i, j int) bool { return runs[i] < runs[j] })
		plan := asSeriesPlan(p.From, p.To)
		t.Logf("%-3s %-14s step %5d s: first %v, median %v (5 runs); %d series, %d points, %.1f MiB JSON",
			w.name, plan.Table, plan.Secs(), first.Round(time.Millisecond), runs[2].Round(time.Millisecond), series, points,
			float64(body)/(1<<20))
	}
}
