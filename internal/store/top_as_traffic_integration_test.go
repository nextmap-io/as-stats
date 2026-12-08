package store

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/nextmap-io/as-stats/internal/model"
)

// TestIntegrationTopASTrafficByIPVersion checks the values of
// TopASTrafficByIPVersion on both plans (flows_raw ≤ 3h, the 5-minute
// rollup above): one ranking on combined traffic, LOCAL_AS excluded, the
// private-use fold, link / direction filters, and per link and per bucket
// v4 + v6 = the unsplit series of TopASTrafficSeries.
func TestIntegrationTopASTrafficByIPVersion(t *testing.T) {
	s, _ := scratchSchema(t, "asstats_it_topas_ipv", 0)
	ctx := context.Background()

	const (
		local = 64496 // LOCAL_AS: on the other side of every flow
		asA   = 64500
		asB   = 64501
		asC   = 64502
		group = model.PrivateASGroup
	)
	if err := s.conn.Exec(ctx, `INSERT INTO as_names (as_number, as_name, country, updated_at)
		VALUES (64500, 'ALPHA', 'FR', now()), (64501, 'BRAVO', 'DE', now()), (64502, 'CHARLIE', 'NL', now())`); err != nil {
		t.Fatal(err)
	}

	// Flows over 30 minutes, an hour ago: inside both windows below, in
	// complete buckets of both plans.
	t0 := time.Now().UTC().Truncate(5 * time.Minute).Add(-time.Hour)
	type f struct {
		src, dst uint32
		ipv      uint8
		link     string
		bytes    uint64
		minute   int
	}
	flows := []f{
		{asA, local, 4, "L1", 3000, 0},
		{local, asA, 4, "L1", 2000, 7},
		{asA, local, 6, "L2", 1000, 14},
		{asA, asC, 4, "L1", 1000, 21}, // between two ranked ASes: in both charts
		{asB, local, 6, "L1", 2500, 0},
		{local, asB, 6, "L2", 1500, 28},
		{asB, local, 6, "", 300, 14}, // no configured link: ranked, never charted
		{asC, local, 4, "L2", 4500, 7},
		{64512, local, 4, "L1", 1000, 21},
		{local, 65001, 6, "L2", 2000, 0},
		{4200000001, local, 4, "L1", 500, 28},
		{local, 0, 4, "L1", 100000, 3}, // LOCAL_AS alone would rank first
	}
	var recs []*model.FlowRecord
	for i, fl := range flows {
		src, dst := net.ParseIP(fmt.Sprintf("198.51.100.%d", i+1)), net.ParseIP(fmt.Sprintf("192.0.2.%d", i+1))
		if fl.ipv == 6 {
			src, dst = net.ParseIP(fmt.Sprintf("2001:db8:ffff::%d", i+1)), net.ParseIP(fmt.Sprintf("2001:db8::%d", i+1))
		}
		dir := model.DirectionInbound
		if fl.src == local {
			src, dst = dst, src
			dir = model.DirectionOutbound
		}
		recs = append(recs, &model.FlowRecord{
			Timestamp: t0.Add(time.Duration(fl.minute)*time.Minute + 17*time.Second), RouterIP: net.ParseIP("192.0.2.250"),
			LinkTag: fl.link, SrcIP: src, DstIP: dst, IPVersion: fl.ipv, SrcAS: fl.src, DstAS: fl.dst,
			Protocol: 6, SrcPort: 443, DstPort: 50000, Bytes: fl.bytes, Packets: fl.bytes / 100, SamplingRate: 1,
			Direction: dir, FlowType: "ipfix",
		})
	}
	if err := s.WriteBatch(ctx, recs); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	plans := []struct {
		name    string
		from    time.Time
		table   string
		stepSec int
	}{
		{"raw", now.Add(-2 * time.Hour), "flows_raw", 60},
		{"rollup", now.Add(-12 * time.Hour), "traffic_by_as", 300},
	}
	for _, pl := range plans {
		t.Run(pl.name, func(t *testing.T) {
			p := QueryParams{From: pl.from, To: now, ExcludeAS: local, Limit: 10}
			if got := asSeriesPlan(p.From, p.To); got.Table != pl.table || got.Secs() != pl.stepSec {
				t.Fatalf("plan = %s / %d s, want %s / %d s", got.Table, got.Secs(), pl.table, pl.stepSec)
			}
			res, from, to, err := s.TopASTrafficByIPVersion(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			if from.Unix()%int64(pl.stepSec) != 0 || to.Unix()%int64(pl.stepSec) != 0 || to.After(now) {
				t.Errorf("window [%s, %s) not on whole %d s buckets before now", from, to, pl.stepSec)
			}

			// Ranking on combined traffic, LOCAL_AS excluded, private ASNs
			// folded (64512 v4 + 65001 v6 + 4200000001 v4). Per version the
			// order would be A, C, group (v4) and B, group, A (v6).
			want := fmt.Sprintf("%d ALPHA 7000 6000 1000; %d CHARLIE 5500 5500 0; %d BRAVO 4300 0 4300; %d %s 3500 1500 2000",
				asA, asC, asB, group, model.PrivateASName)
			if got := rankLabel(res); got != want {
				t.Errorf("ranking = %s\nwant      %s", got, want)
			}

			// Series content, per AS / version / link: sent (bytes_in) and
			// received (bytes_out). BRAVO has no IPv4 chart and its unlinked
			// 300 bytes are in no chart.
			wantSeries := map[string]string{
				fmt.Sprint(asA, " v4"):   "L1 4000/2000",
				fmt.Sprint(asA, " v6"):   "L2 1000/0",
				fmt.Sprint(asB, " v4"):   "",
				fmt.Sprint(asB, " v6"):   "L1 2500/0; L2 0/1500",
				fmt.Sprint(asC, " v4"):   "L1 0/1000; L2 4500/0",
				fmt.Sprint(asC, " v6"):   "",
				fmt.Sprint(group, " v4"): "L1 1500/0",
				fmt.Sprint(group, " v6"): "L2 0/2000",
			}
			for _, r := range res {
				for _, v := range []struct {
					name   string
					series []model.LinkTimeSeries
				}{{"v4", r.SeriesV4}, {"v6", r.SeriesV6}} {
					k := fmt.Sprint(r.ASNumber, " ", v.name)
					if got := seriesLabel(v.series); got != wantSeries[k] {
						t.Errorf("AS%s series = %q, want %q", k, got, wantSeries[k])
					}
					for _, ls := range v.series {
						for _, pt := range ls.Points {
							if pt.Timestamp.Unix()%int64(pl.stepSec) != 0 || pt.Timestamp.Before(from) || !pt.Timestamp.Before(to) {
								t.Errorf("AS%s %s: point %s off the %d s grid of [%s, %s)", k, ls.Tag, pt.Timestamp, pl.stepSec, from, to)
							}
							if pt.PacketsIn*100 != pt.BytesIn || pt.PacketsOut*100 != pt.BytesOut {
								t.Errorf("AS%s %s: packets %d/%d do not match bytes %d/%d", k, ls.Tag, pt.PacketsIn, pt.PacketsOut, pt.BytesIn, pt.BytesOut)
							}
						}
					}
				}
			}

			// v4 + v6 = the unsplit series, per AS, link and bucket.
			unsplit, err := s.TopASTrafficSeries(ctx, QueryParams{From: from, To: to, ExcludeAS: local, Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			whole := map[pointKey]model.TrafficPoint{}
			for _, d := range unsplit {
				addPoints(whole, d.ASNumber, d.Series)
			}
			split := map[pointKey]model.TrafficPoint{}
			for _, r := range res {
				addPoints(split, r.ASNumber, r.SeriesV4)
				addPoints(split, r.ASNumber, r.SeriesV6)
			}
			for k := range whole {
				if k.tag == "" { // the rollup plan of /top/as/traffic keeps unlinked traffic
					delete(whole, k)
				}
			}
			if len(whole) != len(split) {
				t.Errorf("unsplit series has %d (AS, link, bucket) points, split has %d", len(whole), len(split))
			}
			for k, w := range whole {
				if got := split[k]; got != w {
					t.Errorf("%+v: v4 + v6 = %+v, unsplit = %+v", k, got, w)
				}
			}

			// Without the exclusion LOCAL_AS ranks first.
			all, _, _, err := s.TopASTrafficByIPVersion(ctx, QueryParams{From: p.From, To: p.To, Limit: 1})
			if err != nil {
				t.Fatal(err)
			}
			if len(all) != 1 || all[0].ASNumber != local {
				t.Errorf("unexcluded top 1 = %s, want AS%d", rankLabel(all), local)
			}

			// limit 3 keeps BRAVO (no IPv4 at all) and drops the group,
			// which a v4 ranking would have kept.
			top3, _, _, err := s.TopASTrafficByIPVersion(ctx, QueryParams{From: p.From, To: p.To, ExcludeAS: local, Limit: 3})
			if err != nil {
				t.Fatal(err)
			}
			if got := asnList(top3); got != fmt.Sprint([]uint32{asA, asC, asB}) {
				t.Errorf("top 3 = %s", got)
			}

			// Link filter: ranking and series on L2 only.
			l2, _, _, err := s.TopASTrafficByIPVersion(ctx, QueryParams{From: p.From, To: p.To, ExcludeAS: local, Limit: 10, LinkTags: []string{"L2"}})
			if err != nil {
				t.Fatal(err)
			}
			if got, want := rankLabel(l2), fmt.Sprintf("%d CHARLIE 4500 4500 0; %d %s 2000 0 2000; %d BRAVO 1500 0 1500; %d ALPHA 1000 0 1000",
				asC, group, model.PrivateASName, asB, asA); got != want {
				t.Errorf("L2 ranking = %s\nwant           %s", got, want)
			}
			for _, r := range l2 {
				for _, ls := range append(append([]model.LinkTimeSeries{}, r.SeriesV4...), r.SeriesV6...) {
					if ls.Tag != "L2" {
						t.Errorf("L2 filter: AS%d has a %s series", r.ASNumber, ls.Tag)
					}
				}
			}

			// Direction in: the AS as destination (as in TopAS); the tie
			// (2000) is broken on the ASN.
			in, _, _, err := s.TopASTrafficByIPVersion(ctx, QueryParams{From: p.From, To: p.To, ExcludeAS: local, Limit: 10, Direction: "in"})
			if err != nil {
				t.Fatal(err)
			}
			if got := asnList(in); got != fmt.Sprint([]uint32{asA, group, asB, asC}) {
				t.Errorf("direction=in ranking = %s", rankLabel(in))
			}
			for _, r := range in {
				for _, ls := range append(append([]model.LinkTimeSeries{}, r.SeriesV4...), r.SeriesV6...) {
					for _, pt := range ls.Points {
						if pt.BytesIn != 0 {
							t.Errorf("direction=in: AS%d %s has sent bytes %d", r.ASNumber, ls.Tag, pt.BytesIn)
						}
					}
				}
			}
		})
	}
}

type pointKey struct {
	asn uint32
	tag string
	ts  int64
}

func addPoints(m map[pointKey]model.TrafficPoint, asn uint32, series []model.LinkTimeSeries) {
	for _, ls := range series {
		for _, pt := range ls.Points {
			k := pointKey{asn, ls.Tag, pt.Timestamp.Unix()}
			sum := m[k]
			sum.Timestamp = pt.Timestamp.UTC()
			sum.BytesIn += pt.BytesIn
			sum.BytesOut += pt.BytesOut
			sum.PacketsIn += pt.PacketsIn
			sum.PacketsOut += pt.PacketsOut
			m[k] = sum
		}
	}
}

func rankLabel(rows []model.ASTrafficByIPVersion) string {
	var parts []string
	for _, r := range rows {
		parts = append(parts, fmt.Sprintf("%d %s %d %d %d", r.ASNumber, r.ASName, r.Bytes, r.BytesV4, r.BytesV6))
	}
	return strings.Join(parts, "; ")
}

func asnList(rows []model.ASTrafficByIPVersion) string {
	var asns []uint32
	for _, r := range rows {
		asns = append(asns, r.ASNumber)
	}
	return fmt.Sprint(asns)
}

// seriesLabel sums each link series: "tag sent/received; …", in tag order.
func seriesLabel(series []model.LinkTimeSeries) string {
	var parts []string
	for _, ls := range series {
		var in, out uint64
		for _, pt := range ls.Points {
			in += pt.BytesIn
			out += pt.BytesOut
		}
		parts = append(parts, fmt.Sprintf("%s %d/%d", ls.Tag, in, out))
	}
	return strings.Join(parts, "; ")
}
