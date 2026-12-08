-- Seed for TestPerfTopASTrafficByIPVersion (top_as_traffic_perf_test.go). Run
-- against a THROWAWAY ClickHouse with the migrations applied:
--
--   clickhouse-client --database asstats --multiquery < internal/store/testdata/top_as_perf_seed.sql
--
-- 7 days of 5-minute traffic_by_as rows: 2 links x 2 sides x 2 IP versions x
-- 2,000 ASes per bucket (32.3 M rows, volumes skewed by rank), plus one hour of
-- 5 M flows_raw rows between LOCAL_AS 64496 and the same 2,000 ASes (the
-- materialised views add that hour to the rollups as well).

INSERT INTO traffic_by_as (ts, link_tag, direction, as_number, ip_version, bytes, packets, flow_count)
SELECT
    toStartOfFiveMinutes(now()) - INTERVAL 7 DAY + toIntervalSecond(300 * intDiv(number, 16000)) AS ts,
    ['perf-tr1', 'perf-tr2'][1 + number % 2] AS link_tag,
    ['in', 'out'][1 + intDiv(number, 2) % 2] AS direction,
    toUInt32(100000 + intDiv(number % 16000, 8)) AS as_number,
    toUInt8([4, 6][1 + intDiv(number, 4) % 2]) AS ip_version,
    toUInt64(1e10 / (1 + intDiv(number % 16000, 8)) * (0.5 + (cityHash64(number) % 1000) / 1000)) AS bytes,
    intDiv(bytes, 800) AS packets,
    1 + intDiv(bytes, 100000) AS flow_count
FROM numbers(2016 * 16000);

INSERT INTO flows_raw (timestamp, router_ip, link_tag, src_ip, dst_ip, ip_version, src_as, dst_as,
                       protocol, src_port, dst_port, bytes, packets, sampling_rate, direction, flow_type)
SELECT
    toDateTime64(now() - 1 - (number % 3600), 3) AS timestamp,
    toIPv6('::ffff:192.0.2.250') AS router_ip,
    ['perf-tr1', 'perf-tr2'][1 + number % 2] AS link_tag,
    if(intDiv(number, 2) % 2 = 0, toIPv6('::ffff:198.51.100.7'), toIPv6('2001:db8:ffff::7')) AS src_ip,
    if(intDiv(number, 2) % 2 = 0, toIPv6('::ffff:192.0.2.7'), toIPv6('2001:db8::7')) AS dst_ip,
    toUInt8([4, 6][1 + intDiv(number, 2) % 2]) AS ip_version,
    if(intDiv(number, 4) % 2 = 0, toUInt32(100000 + (cityHash64(number) % 2000)), toUInt32(64496)) AS src_as,
    if(intDiv(number, 4) % 2 = 0, toUInt32(64496), toUInt32(100000 + (cityHash64(number) % 2000))) AS dst_as,
    6 AS protocol, 443 AS src_port, toUInt16(1024 + number % 60000) AS dst_port,
    toUInt64(64 + cityHash64(number, 1) % 1436) AS bytes, 1 AS packets, 1000 AS sampling_rate,
    if(intDiv(number, 4) % 2 = 0, 'in', 'out') AS direction, 'ipfix' AS flow_type
FROM numbers(5000000);
