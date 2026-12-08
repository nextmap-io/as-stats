package handler

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestParseTopASByIPVersionParams(t *testing.T) {
	cases := []struct {
		query     string
		wantErr   bool
		wantLimit int
		check     func(t *testing.T, q string, p queryParamsView)
	}{
		{query: "", wantLimit: 50},
		{query: "period=1h", wantLimit: 50},
		{query: "limit=10", wantLimit: 10},
		{query: "limit=1", wantLimit: 1},
		{query: "limit=50", wantLimit: 50},
		{query: "limit=51", wantLimit: 50},
		{query: "limit=5000", wantLimit: 50},
		{query: "limit=0", wantErr: true},
		{query: "limit=-3", wantErr: true},
		{query: "limit=abc", wantErr: true},
		{query: "ip_version=4", wantErr: true},
		{query: "ip_version=6&limit=10", wantErr: true},
		{query: "ip_version=", wantErr: true},
		{query: "from=2026-10-02T00:00:00Z&to=2026-10-01T00:00:00Z", wantErr: true},
		{query: "offset=100&metric=packets", wantLimit: 50, check: func(t *testing.T, q string, p queryParamsView) {
			if p.offset != 0 || p.metric != "" {
				t.Errorf("%s: offset / metric must be ignored, got %d / %q", q, p.offset, p.metric)
			}
		}},
		{query: "links=a&links=b&direction=in", wantLimit: 50, check: func(t *testing.T, q string, p queryParamsView) {
			if !slices.Equal(p.links, []string{"a", "b"}) || p.direction != "in" {
				t.Errorf("%s: links / direction = %v / %q", q, p.links, p.direction)
			}
		}},
		{query: "link=transit1&period=7d", wantLimit: 50, check: func(t *testing.T, q string, p queryParamsView) {
			if !slices.Equal(p.links, []string{"transit1"}) || p.span < 7*24*time.Hour-time.Minute {
				t.Errorf("%s: links / span = %v / %s", q, p.links, p.span)
			}
		}},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/top/as/traffic/ip-version?"+c.query, nil)
		p, err := parseTopASByIPVersionParams(r)
		if (err != nil) != c.wantErr {
			t.Errorf("%q: err = %v, wantErr %v", c.query, err, c.wantErr)
			continue
		}
		if err != nil {
			continue
		}
		if p.Limit != c.wantLimit {
			t.Errorf("%q: limit = %d, want %d", c.query, p.Limit, c.wantLimit)
		}
		if p.IPVersion != 0 {
			t.Errorf("%q: ip_version = %d, want 0", c.query, p.IPVersion)
		}
		if c.check != nil {
			c.check(t, c.query, queryParamsView{
				offset: p.Offset, metric: p.Metric, links: p.LinkTags, direction: p.Direction, span: p.To.Sub(p.From),
			})
		}
	}
}

type queryParamsView struct {
	offset    int
	metric    string
	links     []string
	direction string
	span      time.Duration
}

// Bad parameters are refused before any query: Store is nil here.
func TestTopASTrafficByIPVersionRefusesBadParams(t *testing.T) {
	h := &Handler{}
	for _, q := range []string{"ip_version=4", "limit=0", "limit=x"} {
		rec := httptest.NewRecorder()
		h.TopASTrafficByIPVersion(rec, httptest.NewRequest(http.MethodGet, "/api/v1/top/as/traffic/ip-version?"+q, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", q, rec.Code)
		}
	}
}
