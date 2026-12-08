package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestASTrafficWindowCompleteBuckets(t *testing.T) {
	at := func(h, m, s int) time.Time { return time.Date(2026, 10, 1, h, m, s, 0, time.UTC) }
	cases := []struct {
		name           string
		from, to, now  time.Time
		wantFrom, want time.Time
	}{
		// ≤ 3h: flows_raw, 1-minute buckets; the minute still filling is dropped.
		{"raw 1h", at(11, 2, 30), at(12, 2, 30), at(12, 2, 30), at(11, 3, 0), at(12, 2, 0)},
		// 24h: traffic_by_as, 5-minute buckets.
		{"5-min 24h", at(0, 2, 30), at(0, 2, 30).Add(24 * time.Hour), at(0, 2, 30).Add(24 * time.Hour), at(0, 5, 0), at(0, 0, 0).Add(24 * time.Hour)},
		// 7d: traffic_by_as, 30-minute buckets; `to` in the future is capped at now.
		{"5-min 7d", at(13, 0, 0).Add(-7 * 24 * time.Hour), at(13, 0, 0), at(12, 40, 0), at(13, 0, 0).Add(-7 * 24 * time.Hour), at(12, 30, 0)},
	}
	for _, c := range cases {
		f, to := ASTrafficWindow(c.from, c.to, c.now)
		if !f.Equal(c.wantFrom) || !to.Equal(c.want) {
			t.Errorf("%s: window = [%s, %s), want [%s, %s)", c.name, f, to, c.wantFrom, c.want)
		}
	}
}

// The ranking query of TopASTrafficByIPVersion: plan table, filters, the
// private-ASN fold, names joined after the LIMIT — and no ip_version filter
// (the ranking is on both versions).
func TestTopASTrafficByIPVersionRankingQuery(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name string
		p    QueryParams
		want []string
		not  []string
	}{
		{
			name: "raw",
			p:    QueryParams{From: now.Add(-time.Hour), To: now, LinkTags: []string{"a", "b"}, ExcludeAS: 64496, IPVersion: 4},
			want: []string{"FROM flows_raw t", groupedAS("t.src_as"), groupedAS("t.dst_as"), "t.link_tag IN (@links)",
				"AND t.src_as != @exclude_as", "AND t.dst_as != @exclude_as", "t.ip_version = 4", "t.ip_version = 6",
				"LEFT JOIN " + asNamesLatest},
			not: []string{"@ipv", "ip_version = @"},
		},
		{
			name: "raw direction in keeps the dst side only",
			p:    QueryParams{From: now.Add(-time.Hour), To: now, Direction: "in"},
			want: []string{groupedAS("t.dst_as")},
			not:  []string{groupedAS("t.src_as")},
		},
		{
			name: "rollup",
			p:    QueryParams{From: now.Add(-24 * time.Hour), To: now, LinkTags: []string{"a"}, Direction: "out", ExcludeAS: 64496},
			want: []string{"FROM traffic_by_as t", groupedAS("t.as_number"), "t.link_tag = @link", "t.direction = 'out'",
				"AND t.as_number != @exclude_as", "LEFT JOIN " + asNamesLatest},
			not: []string{"flows_raw", "@ipv"},
		},
		{
			name: "hourly rollup",
			p:    QueryParams{From: now.Add(-200 * 24 * time.Hour), To: now},
			want: []string{"FROM traffic_by_as_hourly t"},
		},
	}
	for _, c := range cases {
		rc := &recordingConn{}
		_, _, _, err := (&ClickHouseStore{conn: rc}).TopASTrafficByIPVersion(context.Background(), c.p)
		if !errors.Is(err, errRecorded) {
			t.Fatalf("%s: expected the recorded error, got %v", c.name, err)
		}
		q := rc.queries[0]
		for _, w := range c.want {
			if !strings.Contains(q, w) {
				t.Errorf("%s: query lacks %q:\n%s", c.name, w, q)
			}
		}
		for _, n := range c.not {
			if strings.Contains(q, n) {
				t.Errorf("%s: query must not contain %q:\n%s", c.name, n, q)
			}
		}
		// Names are joined onto the ranked page, never before the LIMIT.
		if strings.Index(q, "LIMIT @limit") > strings.Index(q, "LEFT JOIN") {
			t.Errorf("%s: name join before the LIMIT:\n%s", c.name, q)
		}
	}
}

func TestASSeriesQuery(t *testing.T) {
	from := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	raw := asSeriesPlan(from, from.Add(time.Hour))
	rollup := asSeriesPlan(from, from.Add(24*time.Hour))

	q := asSeriesQuery(raw, "", true, true, "AND t.ip_version IN (4, 6)")
	for _, w := range []string{
		"FROM flows_raw t", "UNION ALL", groupedAS("t.src_as") + " IN (@asns)", groupedAS("t.dst_as") + " IN (@asns)",
		"INTERVAL 60 SECOND", "AND t.link_tag != ''", "GROUP BY s.as_num, s.period, s.link_tag, s.ip_version",
	} {
		if !strings.Contains(q, w) {
			t.Errorf("raw split query lacks %q:\n%s", w, q)
		}
	}
	// A flow between two listed ASes must reach both charts: no multiIf
	// picking one side.
	if strings.Contains(q, "multiIf") {
		t.Errorf("raw series query attributes a flow to one side only:\n%s", q)
	}
	if q := asSeriesQuery(raw, "out", false, true, ""); strings.Contains(q, "UNION ALL") || !strings.Contains(q, groupedAS("t.src_as")) ||
		strings.Contains(q, "s.ip_version") {
		t.Errorf("raw direction=out query should read the src side only, unsplit:\n%s", q)
	}

	q = asSeriesQuery(rollup, "in", true, true, "")
	for _, w := range []string{"FROM traffic_by_as t", groupedAS("t.as_number") + " IN (@asns)", "t.direction = 'in'",
		"INTERVAL 300 SECOND", "GROUP BY as_num, period, t.link_tag, t.ip_version", "AND t.link_tag != ''"} {
		if !strings.Contains(q, w) {
			t.Errorf("rollup split query lacks %q:\n%s", w, q)
		}
	}
	if q := asSeriesQuery(rollup, "", false, false, ""); strings.Contains(q, "link_tag != ''") || strings.Contains(q, "ip_version") {
		t.Errorf("unsplit rollup query (legacy /top/as/traffic) changed shape:\n%s", q)
	}
}
