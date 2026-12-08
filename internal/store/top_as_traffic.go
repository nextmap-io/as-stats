package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/nextmap-io/as-stats/internal/model"
)

// MaxTopASTrafficLimit caps the number of ASes the per-AS series endpoints
// return: each one carries up to two series per link.
const MaxTopASTrafficLimit = 50

// ASTrafficWindow is the window TopASTrafficByIPVersion reads: [from, to)
// shrunk to the whole buckets of its series plan, so the ranking and the
// charts cover exactly the same rows and no partial bucket (the first one
// cut by `from`, the last one still filling) under-reads (bug #17).
func ASTrafficWindow(from, to, now time.Time) (time.Time, time.Time) {
	start, end, _ := completeBuckets(from, to, now, asSeriesPlan(from, to).Step)
	return start, end
}

// The flows_raw column of the side of a flow an AS sits on. The rollups store
// the side as traffic_by_as.direction: 'out' = the AS was the source (src_as),
// 'in' = the AS was the destination (dst_as) — the AS's own point of view, the
// semantics of the direction filter in TopAS.
const (
	asSideSrc = "src_as"
	asSideDst = "dst_as"
)

// asSidesFor returns the flows_raw AS columns a direction filter keeps.
func asSidesFor(direction string) []string {
	switch direction {
	case "in":
		return []string{asSideDst}
	case "out":
		return []string{asSideSrc}
	default:
		return []string{asSideSrc, asSideDst}
	}
}

// asSeriesQuery builds the per-(AS, bucket, link[, ip_version]) series query
// over plan for the grouped ASNs in @asns, bounded by [@from, @to).
// bytes_in / packets_in are what the AS sent (it was the source: traffic into
// our network), bytes_out / packets_out what it received — the convention of
// ASLinkSeries and the AS detail charts.
//
// On flows_raw each side is its own branch: a flow between two listed ASes
// belongs to both charts, as it does in the rollups (one row per side).
// extra is a list of trusted `AND t.…` fragments (link / ip_version filters).
// linkedOnly drops traffic credited to no configured link (empty link_tag).
func asSeriesQuery(plan seriesPlan, direction string, splitIPV, linkedOnly bool, extra string) string {
	ipvSel, ipvGroup := "", ""
	linked := ""
	if linkedOnly {
		linked = "AND t.link_tag != ''"
	}
	if plan.Raw() {
		if splitIPV {
			ipvSel, ipvGroup = ", s.ip_version", ", s.ip_version"
		}
		var branches []string
		for _, side := range asSidesFor(direction) {
			as := groupedAS("t." + side)
			sent, recv := "sum(t.bytes * t.sampling_rate)", "toUInt64(0)"
			sentP, recvP := "sum(t.packets * t.sampling_rate)", "toUInt64(0)"
			if side == asSideDst {
				sent, recv = recv, sent
				sentP, recvP = recvP, sentP
			}
			branches = append(branches, fmt.Sprintf(`
				SELECT %[1]s AS as_num,
					toStartOfInterval(t.timestamp, INTERVAL %[2]d SECOND) AS period,
					t.link_tag AS link_tag, t.ip_version AS ip_version,
					%[3]s AS bytes_in, %[4]s AS bytes_out,
					%[5]s AS packets_in, %[6]s AS packets_out
				FROM flows_raw t
				WHERE t.timestamp >= @from AND t.timestamp < @to
				  AND %[1]s IN (@asns)
				  %[7]s %[8]s
				GROUP BY as_num, period, link_tag, ip_version`,
				as, plan.Secs(), sent, recv, sentP, recvP, linked, extra))
		}
		return fmt.Sprintf(`
			SELECT s.as_num, s.period, s.link_tag%[1]s,
				sum(s.bytes_in), sum(s.bytes_out), sum(s.packets_in), sum(s.packets_out)
			FROM (%[2]s
			) s
			GROUP BY s.as_num, s.period, s.link_tag%[3]s
			ORDER BY s.as_num, s.period, s.link_tag%[3]s
		`, ipvSel, strings.Join(branches, "\n\t\t\t\tUNION ALL"), ipvGroup)
	}

	if splitIPV {
		ipvSel, ipvGroup = ", t.ip_version", ", t.ip_version"
	}
	dirFilter, _ := buildDirectionFilter(direction)
	asExpr := groupedAS("t.as_number")
	return fmt.Sprintf(`
		SELECT
			%[2]s AS as_num,
			toStartOfInterval(t.ts, INTERVAL %[1]d SECOND) AS period,
			t.link_tag%[4]s,
			sumIf(t.bytes, t.direction = 'out') AS bytes_in,
			sumIf(t.bytes, t.direction = 'in') AS bytes_out,
			sumIf(t.packets, t.direction = 'out') AS packets_in,
			sumIf(t.packets, t.direction = 'in') AS packets_out
		FROM %[3]s t
		WHERE t.ts >= @from AND t.ts < @to
		  AND %[2]s IN (@asns)
		  %[6]s %[7]s %[8]s
		GROUP BY as_num, period, t.link_tag%[5]s
		ORDER BY as_num, period, t.link_tag%[5]s
	`, plan.Secs(), asExpr, plan.Table, ipvSel, ipvGroup, linked, dirFilter, extra)
}

// TopASTrafficByIPVersion ranks the top p.Limit ASes once, on all their
// traffic (both IP versions) over the complete buckets of [p.From, p.To), and
// returns each one's per-link series split into IPv4 and IPv6 — so the two
// charts of an AS always come from the same ranking. Honours p.LinkTags,
// p.Direction (the AS's side, as in TopAS) and p.ExcludeAS; p.IPVersion is
// ignored. Private-use ASNs fold into model.PrivateASGroup in the ranking and
// in the series. Returns the window actually read.
func (s *ClickHouseStore) TopASTrafficByIPVersion(ctx context.Context, p QueryParams) ([]model.ASTrafficByIPVersion, time.Time, time.Time, error) {
	plan := asSeriesPlan(p.From, p.To)
	from, to := ASTrafficWindow(p.From, p.To, s.now())
	limit := p.Limit
	if limit <= 0 || limit > MaxTopASTrafficLimit {
		limit = MaxTopASTrafficLimit
	}

	linkFilter, linkArgs := buildLinkFilter(p.LinkTags)
	var excludeArgs []any
	if p.ExcludeAS > 0 {
		excludeArgs = append(excludeArgs, clickhouse.Named("exclude_as", p.ExcludeAS))
	}

	// Rank first, join names onto the page only (bug #15). Exclusion is on the
	// raw ASN column: LOCAL_AS is public and never folds into the group.
	var inner string
	if plan.Raw() {
		var branches []string
		for _, side := range asSidesFor(p.Direction) {
			excl := ""
			if p.ExcludeAS > 0 {
				excl = fmt.Sprintf("AND t.%s != @exclude_as", side)
			}
			branches = append(branches, fmt.Sprintf(`
					SELECT %[1]s AS as_num,
						sum(t.bytes * t.sampling_rate) AS b,
						sumIf(t.bytes * t.sampling_rate, t.ip_version = 4) AS b4,
						sumIf(t.bytes * t.sampling_rate, t.ip_version = 6) AS b6
					FROM flows_raw t
					WHERE t.timestamp >= @from AND t.timestamp < @to
					  AND t.%[2]s > 0 %[3]s %[4]s
					GROUP BY as_num`,
				groupedAS("t."+side), side, excl, linkFilter))
		}
		inner = fmt.Sprintf(`
				SELECT u.as_num AS as_num, sum(u.b) AS total_bytes, sum(u.b4) AS bytes_v4, sum(u.b6) AS bytes_v6
				FROM (%s
				) u
				GROUP BY u.as_num`, strings.Join(branches, "\n\t\t\t\t\tUNION ALL"))
	} else {
		dirFilter, _ := buildDirectionFilter(p.Direction)
		excl := ""
		if p.ExcludeAS > 0 {
			excl = "AND t.as_number != @exclude_as"
		}
		inner = fmt.Sprintf(`
				SELECT %[1]s AS as_num,
					sum(t.bytes) AS total_bytes,
					sumIf(t.bytes, t.ip_version = 4) AS bytes_v4,
					sumIf(t.bytes, t.ip_version = 6) AS bytes_v6
				FROM %[2]s t
				WHERE t.ts >= @from AND t.ts < @to %[3]s %[4]s %[5]s
				GROUP BY as_num`, groupedAS("t.as_number"), plan.Table, dirFilter, linkFilter, excl)
	}
	topQuery := fmt.Sprintf(`
		SELECT a.as_num, %[1]s AS as_name, a.total_bytes, a.bytes_v4, a.bytes_v6
		FROM (%[2]s
			ORDER BY total_bytes DESC, as_num
			LIMIT @limit
		) a
		LEFT JOIN %[3]s an ON a.as_num = an.as_number
		ORDER BY a.total_bytes DESC, a.as_num
	`, groupedASName("a.as_num", "an.as_name"), inner, asNamesLatest)

	args := []any{
		clickhouse.Named("from", from),
		clickhouse.Named("to", to),
	}
	args = append(args, linkArgs...)
	args = append(args, excludeArgs...)

	rows, err := s.conn.Query(ctx, topQuery, append(args, clickhouse.Named("limit", limit))...)
	if err != nil {
		return nil, from, to, fmt.Errorf("query top AS by IP version: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var results []model.ASTrafficByIPVersion
	index := make(map[uint32]int)
	var asns []uint32
	for rows.Next() {
		r := model.ASTrafficByIPVersion{SeriesV4: []model.LinkTimeSeries{}, SeriesV6: []model.LinkTimeSeries{}}
		if err := rows.Scan(&r.ASNumber, &r.ASName, &r.Bytes, &r.BytesV4, &r.BytesV6); err != nil {
			return nil, from, to, err
		}
		index[r.ASNumber] = len(results)
		asns = append(asns, r.ASNumber)
		results = append(results, r)
	}
	if err := rows.Err(); err != nil {
		return nil, from, to, err
	}
	if len(results) == 0 {
		return []model.ASTrafficByIPVersion{}, from, to, nil
	}

	// One series query for both versions, grouped by ip_version. Rows of no
	// known version (0) count in the ranking but belong to neither chart.
	tsQuery := asSeriesQuery(plan, p.Direction, true, true, linkFilter+" AND t.ip_version IN (4, 6)")
	tsRows, err := s.conn.Query(ctx, tsQuery, append(args, clickhouse.Named("asns", asns))...)
	if err != nil {
		return nil, from, to, fmt.Errorf("query top AS series by IP version: %w", err)
	}
	defer func() { _ = tsRows.Close() }()

	type key struct {
		asn uint32
		ipv uint8
		tag string
	}
	series := make(map[key]*model.LinkTimeSeries)
	var keys []key
	for tsRows.Next() {
		var k key
		var pt model.TrafficPoint
		if err := tsRows.Scan(&k.asn, &pt.Timestamp, &k.tag, &k.ipv, &pt.BytesIn, &pt.BytesOut, &pt.PacketsIn, &pt.PacketsOut); err != nil {
			return nil, from, to, err
		}
		ls, ok := series[k]
		if !ok {
			ls = &model.LinkTimeSeries{Tag: k.tag}
			series[k] = ls
			keys = append(keys, k)
		}
		ls.Points = append(ls.Points, pt)
	}
	if err := tsRows.Err(); err != nil {
		return nil, from, to, err
	}

	sort.Slice(keys, func(i, j int) bool { return keys[i].tag < keys[j].tag })
	for _, k := range keys {
		i, ok := index[k.asn]
		if !ok {
			continue
		}
		switch k.ipv {
		case 4:
			results[i].SeriesV4 = append(results[i].SeriesV4, *series[k])
		case 6:
			results[i].SeriesV6 = append(results[i].SeriesV6, *series[k])
		}
	}
	return results, from, to, nil
}
