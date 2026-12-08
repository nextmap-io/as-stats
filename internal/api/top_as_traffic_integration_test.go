package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/nextmap-io/as-stats/internal/config"
	"github.com/nextmap-io/as-stats/internal/model"
)

// GET /api/v1/top/as/traffic/ip-version through the real router: LOCAL_AS
// excluded, meta (window, limit, step_seconds), the 30 s response cache, and
// /top/as/traffic unchanged next to it.
func TestIntegrationTopASTrafficByIPVersionRoute(t *testing.T) {
	addr := os.Getenv("ASSTATS_IT_CLICKHOUSE")
	if addr == "" {
		t.Skip("ASSTATS_IT_CLICKHOUSE not set")
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, _ := scratchDB(t, addr, "asstats_it_topas_route")

	const local = 64496
	at := time.Now().UTC().Truncate(5 * time.Minute).Add(-30 * time.Minute)
	rec := func(src, dst uint32, ipv uint8, link string, bytes uint64) *model.FlowRecord {
		sip, dip := net.ParseIP("198.51.100.1"), net.ParseIP("192.0.2.1")
		if ipv == 6 {
			sip, dip = net.ParseIP("2001:db8:ffff::1"), net.ParseIP("2001:db8::1")
		}
		return &model.FlowRecord{Timestamp: at, RouterIP: net.ParseIP("192.0.2.250"), LinkTag: link, SrcIP: sip, DstIP: dip,
			IPVersion: ipv, SrcAS: src, DstAS: dst, Protocol: 6, Bytes: bytes, Packets: 1, SamplingRate: 1,
			Direction: model.DirectionInbound, FlowType: "ipfix"}
	}
	if err := s.WriteBatch(ctx, []*model.FlowRecord{
		rec(64500, local, 4, "L1", 1000),
		rec(64500, local, 6, "L2", 3000),
		rec(64501, local, 6, "L1", 2000),
		rec(local, 0, 4, "L1", 90000),
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(NewRouter(ctx, s, &config.APIConfig{LocalAS: local}, "", nil))
	t.Cleanup(srv.Close)

	get := func(path string) (*http.Response, []byte) {
		t.Helper()
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var body json.RawMessage
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return resp, body
	}

	type payload struct {
		Data []model.ASTrafficByIPVersion `json:"data"`
		Meta struct {
			From        time.Time `json:"from"`
			To          time.Time `json:"to"`
			Limit       int       `json:"limit"`
			StepSeconds int       `json:"step_seconds"`
		} `json:"meta"`
	}
	const path = "/api/v1/top/as/traffic/ip-version?period=24h&limit=5"
	resp, body := get(path)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var got payload
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Meta.StepSeconds != 300 || got.Meta.Limit != 5 || got.Meta.To.Unix()%300 != 0 || got.Meta.From.Unix()%300 != 0 {
		t.Errorf("meta = %+v, want step 300, limit 5, window on 5-minute buckets", got.Meta)
	}
	if len(got.Data) != 2 || got.Data[0].ASNumber != 64500 || got.Data[0].BytesV4 != 1000 || got.Data[0].BytesV6 != 3000 ||
		got.Data[1].ASNumber != 64501 || len(got.Data[1].SeriesV4) != 0 || len(got.Data[1].SeriesV6) != 1 {
		t.Errorf("data = %s", body)
	}
	// Empty versions are [] (not null), so clients can iterate them as is.
	var raw struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.Data) == 2 && string(raw.Data[1]["series_v4"]) != "[]" {
		t.Errorf("series_v4 of an AS without IPv4 = %s, want []", raw.Data[1]["series_v4"])
	}

	if resp, _ := get(path); resp.Header.Get("X-Cache") != "HIT" {
		t.Errorf("second identical request not served from the 30 s cache (X-Cache %q)", resp.Header.Get("X-Cache"))
	}

	if resp, body := get("/api/v1/top/as/traffic/ip-version?ip_version=4"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("ip_version=4: status %d (%s), want 400", resp.StatusCode, body)
	}

	// The legacy endpoint keeps its shape and its per-version ranking.
	resp, body = get("/api/v1/top/as/traffic?period=24h&ip_version=6")
	var legacy struct {
		Data []model.ASTrafficDetail `json:"data"`
	}
	if err := json.Unmarshal(body, &legacy); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("legacy: %d %v %s", resp.StatusCode, err, body)
	}
	if len(legacy.Data) != 2 || legacy.Data[0].ASNumber != 64500 || legacy.Data[0].Bytes != 3000 || legacy.Data[1].Bytes != 2000 {
		t.Errorf("legacy /top/as/traffic?ip_version=6 = %s", body)
	}
}
