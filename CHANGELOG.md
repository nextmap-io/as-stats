# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [3.8.0] - 2026-12-08

### Security
- Login: the pending OAuth state, PKCE verifier and an OIDC nonce travel in an
  encrypted, short-lived `as_stats_login` cookie (`SameSite=Lax`, `/auth/`)
  checked by the callback, instead of a server-side table; the ID token's
  nonce is verified. A restart of the API cancels logins in progress (start
  again).
- `API_TRUSTED_PROXIES` (IPs / CIDRs): forwarding hops skipped from the right
  of `X-Forwarded-For` when resolving the client address (rate limiting,
  audit log). Set it to the Docker bridge gateway when a host proxy (Caddy…)
  forwards to the frontend's published port; empty keeps the right-most entry.
- API query bounds: every ClickHouse query of an API request is capped at
  `API_QUERY_MAX_MEMORY` (default 1 GiB), and the routes that scan raw flows
  (flow search and time series, conversations, anomaly explanation, AS peers)
  run at most `API_HEAVY_QUERY_CONCURRENCY` at a time (default 4; then 503
  with `Retry-After`). `/conversations` covers at most 24 hours.
- Flow search over more than 24 hours: an IP / CIDR filter counts as selective
  only from /16 (IPv4) or /32 (IPv6).
- `COLLECTOR_ALLOWED_EXPORTERS` refuses an IPv4-mapped prefix shorter than /96
  instead of widening it to every IPv4 source.
- Audit log redaction also matches keys that JSON decoding folds onto a field
  name.
- Development compose: ClickHouse (8123, 9000) and the API (8080) are
  published on 127.0.0.1 only.

### Added
- **Traffic › AS graphs** (`/top/as/graphs`): the top networks (10, 25 or 50,
  `?limit=` in the URL), each with its IPv4 and IPv6 traffic side by side,
  stacked and coloured by the link it took (the link colours set in Admin ›
  Links, else one fixed colour per link for the whole page). The two charts
  of a network share one scale; a version with no traffic says so. Every
  network links to its AS page. Charts are drawn as they scroll into view.
  It brings back the per-AS charts the home page had before 3.1, which ranked
  IPv4 and IPv6 separately (an AS could get one chart and not the other). Also reachable from Top AS and the home page.
- `GET /api/v1/top/as/traffic/ip-version`: the top ASes ranked once on both IP
  versions, with `bytes`, `bytes_v4`, `bytes_v6` and per-link `series_v4` /
  `series_v6`. Honours `period` / `from` / `to`, `link` / `links`,
  `direction` (the AS's side, as on `/top/as`) and `LOCAL_AS`; `limit` 1–50
  (default 50); `ip_version` is refused (400). `meta.from` / `meta.to` are the
  whole buckets read, `meta.step_seconds` their width. Cached 30 s like the
  other read routes.

### Changed
- Dependencies: clickhouse-go 2.52, go-oidc 3.22 (go-jose 4.1.8,
  klauspost/compress 1.20.4, brotli 1.3.0, x/sys 0.50), runtime images on
  Alpine 3.25, frontend npm group (11 updates, including typescript-eslint
  8.74, which moves off the vulnerable minimatch 10).
- ClickHouse 26.8: the tested and documented image is now
  `clickhouse/clickhouse-server:26.8.59.11-alpine` (latest 26.8 LTS patch;
  26.8.36.3 remains the minimum for CVE-2026-116366).
- **Upgrade notes:** behind a host reverse proxy that forwards to the
  frontend's published port (the README's Caddy setup), set
  `API_TRUSTED_PROXIES` to the Docker bridge gateway (`docker network inspect
  <project>_default`), or every client shares one rate-limit bucket. Logins
  in progress when the API restarts must be started again. Pages that search
  conversations over more than 24 hours now get an explanation instead of
  data.

### Fixed
- `GET /api/v1/top/as/traffic` on windows of 3 hours or less: a flow between
  two ASes of the list was credited to the source AS only, so the destination
  AS's series under-read. The response is otherwise unchanged.

## [3.7.2] - 2026-11-15

### Security
- Go dependencies: `github.com/andybalholm/brotli` v1.2.7 (GO-2026-6888) and
  `github.com/klauspost/compress` v1.20.3 (GO-2026-6865, via clickhouse-go 2.51). `govulncheck ./...`
  reports no vulnerabilities.
- Collector exporter allow-list: `COLLECTOR_ALLOWED_EXPORTERS` (comma-separated
  IPs / CIDRs). When set, NetFlow / IPFIX / sFlow datagrams from other sources
  are dropped before decoding and counted in
  `asstats_datagrams_rejected_total{listener}`. Unset keeps the previous
  behaviour (any source) and logs a warning at startup. The collector must see
  the routers' real addresses (host networking); keep firewalling UDP
  2055 / 6343 as well.
- NetFlow v9 / IPFIX template cache: each exporter (router IP) holds at most
  1,000 templates. At that cap it can still re-send (replace) its own, but new
  template IDs are refused and counted in
  `asstats_templates_refused_total{router}`. When the whole cache (10,000) is
  full, the least recently refreshed template is evicted in constant time
  instead of a scan of the whole cache. Templates still never expire by age.
- Validate alert ids: `POST /alerts/{id}/ack` and `/resolve` answer 400 for an
  id that is not a UUID and 404 for an unknown alert, before any ClickHouse
  mutation is issued.
- Flow search bounds: `GET /flows/search` (JSON and CSV) and
  `/flows/timeseries` over a window longer than 24 hours now require an IP or
  prefix, AS or port filter, and answer 400 with "searches over more than 24
  hours need an IP or prefix, AS or port filter" otherwise; the Flow Search
  page shows that message. Link, protocol, IP version and minimum bytes alone
  do not count as selective.
- API response cache: a request's `Cache-Control: no-cache` no longer skips the
  30 s cache. The UI never sent it; its refresh buttons keep working and get
  data at most 30 s old, as before. Scripts that relied on the header now get
  cached responses (`X-Cache: HIT`).
- Audit log: host group create / update / delete are now recorded
  (`hostgroup_create`, `hostgroup_update`, `hostgroup_delete`). Request bodies
  stored in `audit_log.params` are redacted: `url` fields keep only scheme and
  host (`https://hooks.slack.com/***`), every `headers` value becomes `***`
  (names kept), and password / secret / token fields become `***`. A body that
  is not a complete JSON object is no longer stored. Existing audit rows are
  unchanged.
- Containers: the api, collector and migrate images run as an unprivileged
  user (`asstats`, uid / gid 10001) instead of root. Every port they bind is
  ≥ 1024, so the default setups need no change. A BGP helper run by the API
  (`BGP_*_CMD`) that reaches a mounted daemon control socket or writes a
  mounted file now needs that socket / file to be accessible to uid or gid
  10001 (or `user:` overridden in compose).
- nginx (frontend image): `/assets/` responses now carry the same security
  headers as every other response. They live in one snippet,
  `/etc/nginx/snippets/security-headers.conf`, included by the server block
  and by each location that sets its own headers; a custom `nginx.conf` that
  replaces the shipped one must include it (or repeat the headers) too.

### Fixed
- Revoking an API token (Admin › Tokens, `DELETE /admin/tokens/{id}`) always
  failed with HTTP 500: the statement also tried to update `updated_at`, the
  table's version column, which ClickHouse refuses. Tokens that operators
  tried to revoke are still active: revoke them again after upgrading.
  Revocation now takes effect before the API answers 204
  (`TestIntegrationRevokeTokenIsImmediate`).

### Changed
- Pages are loaded on demand (`React.lazy`): first-load JavaScript drops from
  303 kB (gzip) to 238 kB on the dashboard and 118–133 kB on Search, Admin,
  BGP and Live threats.
- NetFlow prefix formatting without `fmt` / `net.IP.Mask`: NetFlow v5 decoding
  is 62 % faster (7.9 → 3.0 µs per 30-record packet, 331 → 151 allocations).
  A v5 mask longer than 32 now yields no prefix (as v9 / IPFIX already did)
  instead of `<nil>/40`.
- About 280 lines of dead code removed (Go and frontend), plus the unused
  `class-variance-authority` and `date-fns` dependencies.
- Dependencies: clickhouse-go 2.51, oauth2 0.38, go-jose 4.1.6,
  OpenTelemetry 1.47, frontend npm group (13 updates).

## [3.7.1] - 2026-11-15

### Security
- **Authentication bypass (critical, all versions up to 3.7.0).** `/auth/login`
  stored the OAuth state in the session store as `oidc_state:<state>`, and the
  auth middleware accepted any entry of that store: the state returned by the
  unauthenticated login redirect, sent back as the `as_stats_session` cookie
  or as a bearer token, authenticated the caller for 5 minutes, renewable at
  will. That gave viewer-level access (flow search and CSV export, alerts,
  Live Threats, every non-admin read) and alert ack / resolve; admin routes
  stayed closed. Pending logins now live in their own single-use, bounded
  store, and the middleware only accepts sessions with the `admin` or
  `viewer` role. **Upgrade any internet-reachable instance.**
- ClickHouse 26.8: the tested and documented image is now
  `clickhouse/clickhouse-server:26.8.36.3-alpine`. Earlier 26.8 builds are
  affected by CVE-2026-116366 (unauthenticated remote code execution, fixed in
  26.3.62.3 / 26.8.36.3 / 26.9.27.3 / 26.10.3.7). Sites running 26.8 should
  set `CLICKHOUSE_IMAGE` to it and recreate the `clickhouse` service.

## [3.7.0] - 2026-10-27

### Security
- BGP blackholing: every block (manual, from an alert, automatic) now passes
  safety rails — an allow-list (`BGP_ALLOWED_PREFIXES`, else the LOCAL_AS
  prefixes; nothing = every block refused), protected addresses (BGP peer,
  next hops, router id, `BGP_PROTECTED_PREFIXES`), reserved ranges, host
  routes only by default (`BGP_MIN_PREFIX_LEN_V4/_V6`, floors /24 and /48),
  `BGP_MAX_ACTIVE_BLOCKS` (50) and `BGP_AUTO_BLOCK_MAX_PER_HOUR` (10). Before,
  any address — the default route's `0.0.0.0`, the BGP peer itself — could be
  announced.
- BGP command templates are parsed into arguments and run without a shell,
  with a minimal environment (the API's ClickHouse password, OIDC secret and
  token are no longer inherited), a hard timeout that also stops children,
  and bounded output.
- Collector → API auto-block is authenticated: `POST /internal/bgp/blocks`
  with `Authorization: Bearer $BGP_API_TOKEN` (outside `/api/v1`, not proxied
  by nginx). Every block, withdrawal, refusal and expiry is in the audit log.

### Fixed
- Auto-block (`auto_block` rule action) never worked: the collector's
  requests were rejected by the API's CSRF check.
- Blocking from an alert did not record the block: it was missing from the BGP
  page and, after an API restart, its route stayed announced forever.
- Blocks survive restarts: the API reloads them (retrying until ClickHouse
  answers), withdraws the ones that expired meanwhile and re-announces the
  others with their original expiry. A failed announce marks the block
  `failed` instead of leaving an untracked route.
- Withdrawing an address that is not blocked answers 404 instead of
  "unblocked"; a withdrawal the daemon refuses is reported (502) and retried.
- IPv6 blackholes: a separate `BGP_NEXT_HOP_V6`; refused clearly without it.
- The default gobgp status command now runs (the BGP page always said
  "unknown"); the BIRD and FRR examples in the docs were wrong (no
  `birdc route add`; `{peer_as}` placeholder unsupported).
- **Alert false positives** (production: ~5,150 alerts in 10 days, none
  acknowledged, mostly busy servers at their usual level):
  - `port_scan` counted every distinct destination port of a local source,
    so servers replying to clients' ephemeral ports "scanned" all day. It now
    confirms its hot-table candidates on `flows_raw` and counts only
    connection probes (TCP SYN without ACK; UDP / flagless TCP from port
    ≥ 1024 to port < 1024).
  - Flapping: an alert that resolved and fired again re-alerted (and
    notified) every ~20 minutes. Within the re-arm window
    (`max(cooldown_seconds, ALERT_REARM_WINDOW)`, default 1 h) the engine now
    re-opens the previous alert silently (`reopen_count`, shown as
    "re-opened ×N"); a value ≥ 2× the alert's peak is still a new incident,
    and `auto_block` rules re-announce on a re-open.
  - Acknowledging an alert that was still firing created a duplicate alert;
    acknowledged alerts are now heartbeated.
- Alert, rule, webhook and audit-log inserts use the native protocol instead
  of `INSERT … VALUES` with rendered literals, which the server's fast VALUES
  parser rejected on every insert (`CANNOT_PARSE_INPUT_ASSERTION_FAILED` in
  `system.errors`, ~16k a day).

### Added
- `BGP_DRY_RUN`, reconciliation with the daemon's RIB (`BGP_ROUTES_CMD`,
  default for gobgp; missing routes re-announced, unknown ones listed and
  withdrawable), NO_EXPORT by default (`BGP_EXTRA_COMMUNITIES`),
  `BGP_DEFAULT_DURATION`, `BGP_MAX_DURATION`, `BGP_COMMAND_TIMEOUT`,
  `BGP_RECONCILE_INTERVAL`, `{prefix}` / `{communities}` / `{local_as}` /
  `{peer_as}` placeholders, `ASSTATS_BGP_*` variables for wrapper scripts.
- `scripts/bgp/bird-rtbh.sh` and `scripts/bgp/frr-rtbh.sh`.
- Prometheus: `asstats_bgp_blocks_active`, `asstats_bgp_block_requests_total`,
  `asstats_bgp_withdrawals_total`, `asstats_bgp_commands_total`,
  `asstats_bgp_command_duration_seconds`, `asstats_bgp_daemon_up`,
  `asstats_bgp_rib_missing`, `asstats_bgp_rib_orphans`,
  `asstats_bgp_reannounced_total`, `asstats_bgp_auto_block_requests_total`.
- BGP page rebuilt: daemon state, limits in use, active blocks with their
  alert and expiry, withdraw with confirmation, unknown routes, the rules in
  force, history with outcome. One block dialog (BGP page, Alerts, Live
  Threats) states the impact and lets you choose the duration.
- Migration 000019: `bgp_blocks.dry_run`.
- `baseline_factor` on `volume_in` / `volume_out` rules (migration 000020):
  fire only when the host is also N× its usual level (per-minute p99 at the
  same time of day over 7 days). Hosts without history are judged on the
  threshold alone. Editable in Admin › Alert Rules, which can now edit rules.
  Live Threats counts such a rule as firing only under the same condition.
- Seeded rules: "High inbound volume" / "High outbound volume" 2×,
  "Sustained outbound exfiltration" 3×. **Existing installs**: the collector
  applies them once at startup, only to the 3.6 seeded rules still exactly as
  seeded (thresholds, window, severity, description); edited rules are kept.
- `ALERT_REARM_WINDOW` (default `1h`); metrics
  `asstats_alerts_reopened_total`, `asstats_alerts_baseline_suppressed_total`.
- Alert replay test (`TestIntegrationAlertReplay`): the 3.6 and current
  engines over a synthetic day of benign busy hosts and attacks.

### Changed
- **Upgrade notes (BGP):** auto-block needs `BGP_API_TOKEN` on the API and
  the collector; set `BGP_ALLOWED_PREFIXES` (or `LOCAL_AS`) or every block is
  refused; templates using shell syntax (`|`, `;`, `>`…) are refused at
  startup — move them to a script; IPv6 needs `BGP_NEXT_HOP_V6`; NO_EXPORT is
  added to gobgp announces (`BGP_EXTRA_COMMUNITIES=` to drop it);
  `BGP_ROUTER_ID` is optional; an invalid BGP setting stops the API at
  startup instead of silently falling back to a log-only blocker. Durations
  outside 1 min – `BGP_MAX_DURATION` are refused (400) instead of clamped.
- `POST /bgp/blocks` and `POST /alerts/{id}/block` answer 201 with the block,
  200 with the existing block when the target is already blocked (was 409 /
  a bare status).
- **Second design review with impeccable** (`docs/design-review/impeccable-2026-10-b.md`):
  one by-link chart with an IP-version switch on Links and AS detail; the
  global time bar hidden on pages with their own clock; round axis values and
  clock-aligned time ticks; one table header style; every state colour carries
  its word (disks, settings no longer green); Live threats on the incident
  path from the home; flow rows say when a flow happened; AA contrast on the
  rule badges; values keep their unit on phones.

## [3.6.1] - 2026-10-26

### Security
- Development dependencies only (the production bundle was not affected —
  `npm audit --omit=dev` was clean): undici 8.12.2+ through jsdom 30.1.3
  (GHSA-4qv8-2p9j-2685, GHSA-f72v-6w45-q472, GHSA-xjj6-f33q-929c) and zod
  4.6.7 (GHSA-mrhx-c7xc-m3w5). `npm audit` now reports nothing.
- Frontend image: curl / libcurl 8.23 from Alpine (picked up by the
  build-time `apk upgrade`).

### Changed
- Dependencies: chi 5.5.0; React 19.3.1, TanStack Query 5.104.4,
  lucide-react 1.59, eslint 10.13, vitest 5.0.5, typescript-eslint 8.71.2.

## [3.6.0] - 2026-10-22

### Added
- **ClickHouse 26.8 LTS support.** The compose files take the server image
  from `CLICKHOUSE_IMAGE`; the default stays 24.3 until the operator
  switches. `docs/upgrades/clickhouse-26.8.md` is the tested runbook, covering
  the AVX2 pre-check, the snapshot, a soak period with
  `merge-tree-downgrade-compat.xml.example`, and rollback with
  `scripts/clickhouse/drop-system-logs.sh`. CI runs the integration suite
  on both versions.

### Fixed
- Inserts stay synchronous on ClickHouse 26.2+, which turned `async_insert`
  on by default.
- Admin › Storage "oldest data", the port-history notice and the retention
  followers ignore the empty parts that 26.8 leaves behind after a TTL drop.
- `text_log`, `error_log`, `query_metric_log` and
  `background_schedule_pool_log` are capped at 7 days. ClickHouse enables
  them by default from 24.8, and `text_log` logs at trace level.

## [3.5.1] - 2026-10-22

### Security
- Images rebuilt on the October security releases: Alpine 3.24.3 (OpenSSL
  3.5.9, musl, zlib, expat, c-ares, brotli, CA bundle), nginx 1.31.8, Go
  1.27.3 for the binaries, Node 26.12.1 for the frontend build (Node does not
  run in production). The runtime stages now run `apk upgrade` so a release
  never ships packages older than the current Alpine point release.
- CI and the release workflow build and test with the same Go (1.27) and Node
  (26) as the images; the release binaries were still built with Go 1.26.
- `npm audit` and `govulncheck` report no vulnerable dependency.

## [3.5.0] - 2026-10-21

### Changed
- **Design review with [impeccable](https://github.com/pbakaus/impeccable)**
  (report in `docs/design-review/impeccable-2026-10.md`): its detector went
  from 98 findings to 0 on the rendered pages, light and dark, desktop and
  phone. Sortable table headers and navigation menus work from the keyboard;
  alert actions no longer clip on a phone and Resolve is a labelled button;
  the active time range stays visible on a phone; an IP's page states the
  active incident on that host; pages of a disabled feature say which setting
  enables them instead of showing errors; one segmented control replaces nine
  hand-rolled switches; chart labels stay legible over the data; utilisation
  states carry a word, not only a colour; heading outline and AA contrast fixed.

### Fixed
- **Port statistics counted every flow twice, and their "direction" was not a
  direction.** `traffic_by_port` was fed by two views over the same flows: one
  stored each flow as "in" under its destination port, the other stored it
  again as "out" under its source port. Totals were doubled, Top Protocols
  showed inbound = outbound for every protocol, and Top Ports listed the
  ephemeral client ports of every download. Migration 000018 replaces them by
  one view: each flow once, `in` / `out` = the direction of the configured
  link it crossed, under its **service port** (the lower of its two ports; the
  non-zero one if one is 0; none for ICMP / ICMPv6 and portless protocols).
  Flows on no configured link are stored without a direction and are not
  listed under Inbound / Outbound, like the link totals. Percentages are now
  per direction, and a port links to Flow Search on either side
  (`/flows/search?port=`, new).
- **Upgrade: port history restarts at 3.5.** The old rows cannot be split back
  into flows, so they are not converted: the migration keeps them as
  `traffic_by_port_legacy` (atomic `EXCHANGE TABLES`, milliseconds, the
  collector keeps inserting; no INSERT fails) and starts an empty
  `traffic_by_port`. Top Protocols, Top Ports and Changes › port movers read
  only the new table and show a note while the selected window reaches back
  before the upgrade (`meta.port_history_since`). The legacy table is never
  shown, follows the `traffic_by_port` retention and cold tier, and empties
  itself; Admin › Storage lists it as *legacy (pre-3.5 port stats)*.
- **Private-use ASNs listed one by one on the IP page.** "Traffic by AS" on an
  IP's detail page, `/as/{asn}/peers` and the anomaly explanation's top source
  ASes now fold 64512–65534 and 4200000000–4294967294 into the single
  "Private / Internal" row, like every other view. That row is never a link,
  in the anomaly explanation and conversations included, and scheduled
  reports no longer print it as "AS4294967295".
- Flow Search opened from another page now applies the protocol, port and AS
  filters and the period of the link (it only read the IPs and the range).

## [3.4.0] - 2026-10-20

### Changed
- **Faster Flow Search by IP.** `flows_log` is now sorted by
  (15-minute bucket, destination IP, …) instead of (time, link, protocol,
  port, …) — migration 000017. On a production day (99 M rows): a busy
  destination IP over 24 h went from 2.3 s / 5.2 GiB read to 0.32 s / 73 MiB,
  a busy source IP from 2.6 s / 6.2 GiB to 1.1 s / 1.5 GiB (bloom filter now
  at granularity 1); 15-minute windows are unchanged (0.16 s) and the table is
  ~14 % smaller (892 MiB vs 1.01 GiB per day). Every flow-log query also states the 15-minute key range, which
  ClickHouse 24.3 does not derive from the `ts` bounds on its own.
- **Upgrade: no manual step, no data copy.** The migration keeps the existing
  table as `flows_log_legacy` (atomic `EXCHANGE TABLES`, milliseconds, the
  collector keeps inserting — no flow lost or duplicated). Flow Search, its
  time series and Conversations read both through the `flows_log_all` Merge
  table. `flows_log_legacy` follows the `flows_log` retention and cold tier and
  empties itself within that retention; Admin › Storage shows it read-only as
  *legacy (pre-3.4 layout), expires by itself*.
- The retention reconciler switches a table that has a cold tier configured
  but sits on ClickHouse's `default` storage policy to the server's hot/cold
  policy when exactly one qualifies (first volume `default`, then `cold`), and
  logs it — the new `flows_log` inherits `hot_cold` on its own.

### Fixed
- `cmd/migrate` recorded `schema_migrations.recorded_at` truncated to the
  second, so a migration's `applying` and `applied` events could tie and a
  later run could read a completed migration as dirty and refuse to start.
  Events are now recorded at nanosecond precision and ties resolve to the
  later status.

## [3.3.0] - 2026-10-19

### Added
- **Hot / cold storage tier.** Tables whose ClickHouse storage policy has a
  volume named `cold` (e.g. a second, slower disk) can keep recent data on the
  fast disk and older data on the cold one: set "Move to cold after (days)" in
  Admin › Storage (`cold_after_days`, migration 000016). The retention
  reconciler writes `TTL … TO VOLUME 'cold', … DELETE` and moves partitions
  that predate the rule (at most 3 per table per cycle). See "Cold storage on
  a second disk" in the README; on ClickHouse 24.3 the hot volume of the
  policy must be named `default`.
- Admin › Storage shows every disk and the hot / cold split per table.
- `scripts/demo/`: a throwaway stack with two weeks of invented traffic for a
  fictional network (AS64500, documentation prefixes), used for screenshots.

### Changed
- README rewritten: what AS-Stats is for, a feature overview checked against
  the code, screenshots (light and dark), a shorter quick start.
- Dependencies: clickhouse-go 2.49; TanStack Query 5.104.2, lucide-react 1.55,
  vite 8.3.4, vitest 5.0.4, typescript-eslint 8.71.1.

## [3.2.0] - 2026-10-14

### Added
- **Smarter Live Threats.** Each local host is compared with its own usual
  level (per-minute p50/p95 around the same time of day over the previous
  7 days) and ranked by how abnormal it is, not by raw volume: a busy host at
  its usual level stays quiet. Rows carry the deviation (×ratio), when it
  started, a 60-minute sparkline against the usual peak, and attack
  signatures in plain words — inbound SYN flood, UDP/ICMP flood,
  amplification (reflector source ports such as NTP/DNS/SSDP/memcached),
  small packets, many sources; outbound port scan, host sweep, SMTP burst,
  outbound flood — with a one-sentence explanation. Levels are normal /
  watch / incident, as on the home page.
- Live Threats **Outbound** view for compromised local hosts.
- Flow Search accepts `src_ip`, `dst_ip`, `from`, `to` in the URL (Live
  Threats links to a pre-filtered search).

### Changed
- `GET /threats/live` returns `{direction, window_seconds, checked, normal,
  rows}` and takes `direction`, `window`, `limit`, `all`.
- ICMP and UDP flood rules are now taken into account when computing a
  host's closeness to a rule (they were skipped).

## [3.1.0] - 2026-10-13

### Added
- **New UI ("Ledger")**: Archivo with tabular figures, rules instead of boxed
  cards, colour reserved for abnormal states. Light and dark themes.
- **New home page**: a status strip where only abnormal items light up
  (alerts, link load, ingestion, disk), total traffic on one mirrored chart
  with a Both / IPv4 / IPv6 switch and a compare-previous overlay, links
  against capacity (small charts scaled to each link's capacity), and top
  networks on one shared scale. The day × hour heatmap moved to
  Network › Changes.
- `GET /api/v1/status/live`: cheap per-router health (last 10 minutes only)
  and disk usage; drives the header health dot.
- `meta.step_seconds` on every time-series / percentile response.
- Collector: sampling rate read from NetFlow v9 / IPFIX options data, per
  router / source / sampler, with `COLLECTOR_SAMPLING_OVERRIDE` as a fallback.
- Collector metrics: per-router sampling rate, data sets dropped for lack of a
  template, pipeline queue fill, UDP receive buffer and socket drops; protocol
  label split into netflow5 / netflow9 / ipfix / sflow. pprof on the metrics
  listener, only when the `/metrics` guard is configured.

### Fixed
- **p95 and utilisation were off by up to 24×**: buckets finer than the
  source table (too high on 4–6 h windows) or rates computed with a guessed
  bucket (too low on 36 h+). Buckets are now never finer than the table read,
  and the UI converts with the step the API actually used.
- **Link utilisation now uses the busier direction** (`max(in, out)`) instead
  of `in + out`; "now" is the last complete bucket; the saturation forecast is
  fitted on the daily p95. The `link_capacity` alert uses the same rules.
- **Totals could double** while `as_names` / `links` held unmerged duplicate
  rows (e.g. right after editing a link). Names are joined after aggregation,
  on deduplicated rows.
- **Collector restarts lost the buffered tail** (up to one flush of flows).
  Shutdown now drains every stage and waits for the final INSERT
  (`COLLECTOR_SHUTDOWN_TIMEOUT`, compose `stop_grace_period: 60s`).
- Link double counting when an uplink has both input and output NetFlow
  monitors: flowDirection (field 61) decides which interface is credited.
- A NetFlow record with `IN_BYTES` and `OUT_BYTES=0` was stored with 0 bytes.
- Prefixes were lost when the mask field preceded the address in a template;
  invalid masks produced `<nil>/200`.
- IPFIX options records (e.g. sampling announcements) were stored as flows.
- sFlow expanded flow samples were parsed with the wrong layout and produced
  no flows.
- Alert rules evaluated the partial current minute, under-reading rates.
- Block on an alert reported success when BGP was disabled; it now returns
  409, and 422 for alerts that do not target a host. `custom` rules are
  rejected (they were never evaluated).
- Scheduled reports ranked the local AS first.
- pps mode divided bytes; In/Out colours were inverted on parts of AS detail.
- `user-scalable=no` blocked pinch-zoom.

### Changed
- Collector defaults: `COLLECTOR_FLUSH_INTERVAL` 15 s (was 5 s) and
  `COLLECTOR_BATCH_SIZE` 50 000 — about −83 % parts and −74 % merge I/O. Each
  INSERT is bounded by `COLLECTOR_FLUSH_TIMEOUT` (30 s) and never retried.
  **If you pin `COLLECTOR_FLUSH_INTERVAL` in a compose override, update it.**
- NetFlow templates no longer expire by age; a re-send replaces them.
- Faster read paths: typed IPv6 range predicates for prefix filters
  (~5× faster), `/as/{asn}/ips?scope=external` reads `traffic_by_ip` instead
  of scanning `flows_raw`, concurrent and 30 s-cached AS / IP / link detail
  pages.
- `/overview` no longer returns `top_as` / `top_ip`; `/ip/{ip}` no longer
  resolves PTR inline (use `/dns/ptr`).

## [3.0.2] - 2026-09-28

### Fixed
- **Lowering a retention did not free the old data.** The reconciler's
  `MODIFY TTL` is metadata-only (`materialize_ttl_after_modify = 0`), so parts
  already merged kept the expiry computed under the previous retention, and
  closed partitions are never merged again. Cutting `flows_log` from 180 to 60
  days left ~38 GB of partitions scheduled to expire months later. The
  reconciler now drops whole partitions whose newest row is past the retention
  (plus one grace day) — no rewrite, and it works on a nearly full disk.
  **On upgrade, the first reconcile removes any partition already outside its
  configured retention.**
- The collector healthcheck probed UDP 2055 with an empty datagram, logging
  ~5,700 decode errors a day and drowning `asstats_decode_errors_total`. The
  collector now serves `/healthz` on its metrics listener
  (`COLLECTOR_PROMETHEUS_ADDR`, default `:9090`).

### Changed
- Go toolchain / images: golang 1.27-alpine; go-oidc 3.21, chi 5.3.2,
  oauth2 0.37.
- Frontend: React 19.3, react-router 7.18.4, TanStack Query 5.103, vitest 5.
  TypeScript pinned to `~6.0.3` (`typescript-eslint` still caps its peer at
  `<6.1.0`).

### Security
- vitest / @vitest/mocker path-traversal advisory (dev only) — fixed by vitest 5.
- @humanfs/node symlink-following copy advisory (dev only) — 0.16.8.


## [3.0.1] - 2026-08-25

### Changed
- Frontend dependency refresh only — no functional change. `lucide-react`
  1.30.0 → 1.31.0, plus dev-only bumps of `typescript-eslint` 8.66.0 → 8.67.0,
  `eslint-plugin-react-refresh` 0.5.4 and `globals` 17.11.0.

  TypeScript stays on 6.x deliberately: `typescript-eslint` still declares
  `peer typescript ">=4.8.4 <6.1.0"`, so TypeScript 7 makes a plain `npm ci`
  fail with ERESOLVE. Dependabot is configured to ignore `typescript >=6.1.0`
  until that peer range opens up.

## [3.0.0] - 2026-08-11

Major release. Adds the v2 analytics modules, a real migration runner, and a
large round of correctness and stability fixes found by a full audit.

### Added
- **Schema migration runner** (`cmd/migrate`, `Dockerfile.migrate`). Migrations
  are embedded in the binary and their SHA-256 recorded and verified, so a
  released image always executes exactly the SQL it was built with. Replaces
  relying on ClickHouse's `docker-entrypoint-initdb.d`, which only ever ran on
  a *fresh* volume — existing deployments silently never got new migrations.
  **Migration files must never be edited after release.**
- **Retention subsystem** (Module A). DB-backed `retention_policies`, a
  reconciler that applies divergent TTLs, soft-delete purging, and storage
  observability via `GET /admin/storage` + `PUT /admin/retention/{table}`.
- **Capacity planning** (Module B): utilisation %, linear-regression forecast
  and a load-duration curve per link.
- **Country analytics** (Module C): AS-level geo via `as_names.country`.
- **Changes** (Module D1): movers, talkers, p50/p95/p99 percentiles and a
  previous-window comparison overlay.
- **Scheduled reports** (Module D2): HTML + CSV email reports over SMTP
  (`FEATURE_REPORTS`).
- **Anomaly detection** (Module E): median + MAD baseline over same-hour-of-week
  history, with a contributor breakdown endpoint.
- **Multi-metric analytics** (Module F): Top-N by bytes / packets / flows,
  in-out asymmetry, and a bidirectional conversations explorer.
- **Read-only API tokens** (Module G): Bearer tokens restricted to safe methods.
- **UI modules U1-U10**: command palette, richer time-range picker, density
  toggle, day x hour traffic heatmap, treemap/donut, generic data table,
  universal CSV export, and accessibility work.
- **Admin-only System Status page** aggregating ingestion, storage and
  retention, enabled features and the active-alert summary.
- **Prometheus metrics for the ingest path**: `asstats_batch_write_errors_total`,
  `asstats_flows_dropped_total` and `asstats_timestamps_clamped_total`, plus the
  previously-declared-but-never-incremented `asstats_flows_received_total` and
  `asstats_decode_errors_total`. A stalled ingest is now visible instead of
  looking identical to idle traffic.
- **ClickHouse system-log cap**: a shipped `config.d` snippet TTLs the
  `system.*_log` tables at 7 days. They share the data volume and are unbounded
  by default.

### Changed
- **Private-use ASNs collapse into a single "Private / Internal" entry** in the
  AS-keyed views (Top AS, movers/talkers, conversations). On a real deployment
  they accounted for 37% of traffic spread over a dozen anonymous rows. The
  fold is applied to the grouping key before `GROUP BY`, so sums, ordering and
  percentages stay exact.
- Header navigation grouped into themed dropdown menus.
- The day x hour heatmap uses its own multi-week lookback instead of the global
  time filter — a weekly pattern needs several weeks of samples per slot.

### Fixed
- **Alert thresholds were effectively ~4x too lenient.** `traffic_by_dst_1min`
  and `traffic_by_src_1min` are `AggregatingMergeTree` but declared their
  counters as plain `UInt64`; that engine keeps one arbitrary value per sorting
  key and discards the rest. Measured on production: 67.1 GB of real traffic in
  a 10-minute window was stored as 17.2 GB. Now
  `SimpleAggregateFunction(sum, UInt64)` (migration 000015, metadata-only).
- **`ALTER TABLE ... MODIFY TTL` without `materialize_ttl_after_modify = 0`.**
  ClickHouse defaults it to `1`, so every retention change enqueued a mutation
  rewriting every part of the table — tens of GB of write amplification on the
  disk an operator is usually trying to free. This turned a full disk into a
  20-hour ingestion outage.
- **A zero-length NetFlow v9 / IPFIX template wedged a decoder goroutine** in an
  infinite allocating loop, reachable from one malformed or spoofed UDP packet.
- **Exporter timestamps were trusted unvalidated** although `flows_raw.timestamp`
  is both the partition key and the TTL column, so a router with a broken clock
  created partitions that never expired. Now clamped to receive time outside
  `[-24h, +5m]`.
- **CSRF cookie was never issued to non-admins**, so every alert ack/resolve
  returned 403. CSRF is now mounted once on the whole `/api/v1` tree.
- **Rate-limit bucket key was client-controlled**: the left-most
  `X-Forwarded-For` entry was trusted although the shipped nginx *appends* to
  it. Forwarded headers are now honoured only from a trusted peer, right-most
  entry, and the visitor map is bounded.
- **`/metrics` IP allow-list was bypassable** with a single forged header.
- **Flow Search never matched an IPv4 CIDR** — raw CIDRs were compared against
  IPv6 columns storing IPv4 as `::ffff:a.b.c.d`.
- **`/as/{asn}/ips` and `/as/{asn}?link=` returned HTTP 500** and Top AS / Top
  Country percentages silently rendered as 0, all from filter fragments
  referencing a table alias against an unaliased `FROM`.
- Unbounded PTR and HTTP response caches, an SMTP sender with no timeouts that
  could wedge the report scheduler permanently, a shutdown flush that always
  failed because it reused an already-cancelled context, and a chart X axis that
  ballooned sparse data because it was a category axis rather than a time scale.

## [2.0.2] - 2026-04-14

### Fixed
- Chart fill fragmentation on sparse per-AS data.

## [2.0.1] - 2026-04-14

### Fixed
- Table overflow with long IPv6 addresses combined with reverse DNS names.

## [2.0.0] - 2026-04-10

### Added
- **BGP blackhole client** with auto-block, a status page and the full block
  lifecycle (announce / withdraw / history).
- Edit button for hostgroups in the admin panel.

### Fixed
- Spacing between the Threshold and Triggered columns in the alerts table.

## [1.6.4] - 2026-04-10

### Fixed
- `validateRule` rejected valid rules: all rule types are now in the allow-list.

## [1.6.3] - 2026-04-10

### Added
- `smtp_abuse` detection rule type (spam-relay signature).

## [1.6.2] - 2026-04-09

### Fixed
- CSRF cookie was not set on admin GETs, so creating a hostgroup failed.

## [1.6.1] - 2026-04-09

### Fixed
- Vertical alignment of the Alerts severity cards.

## [1.6.0] - 2026-04-09

### Added
- **Hostgroups**, carpet-bombing detection and Live Threats annotation.
- **Prometheus `/metrics` endpoints** on both binaries, with an optional
  IP allow-list / basic-auth guard.

### Changed
- README and docs refreshed for the v1.2 - v1.5 feature set.


## [1.5.0] - 2026-04-08

### Added
- **Sortable columns on the Live Threats table**. Every column header is now
  a button — click to sort, click again to flip the direction. The "Status"
  header sorts on `worst_pct` so the rows with the highest threshold % surface
  to the top regardless of their absolute traffic. Default order is `bps DESC`
  to match the previous behaviour.
- **Sub-5-min resolution on the IP detail page** for the 1h / 3h / 6h views.
  `IPTimeSeries` now queries `flows_raw` directly when the requested window is
  ≤ 6h (new `useRawTableForIP` helper), giving the autoStep-selected bucket
  size (1 min for ≤ 3h, 2 min for ≤ 6h). Longer windows still use the
  pre-aggregated `traffic_by_ip` table (5-min buckets) because scanning many
  hours of `flows_raw` filtered by a single IP starts to noticeably degrade
  the page on busy networks.

  The flows_raw branch matches the IP against `dst_ip` for inbound and
  `src_ip` for outbound (using `toIPv6()` to handle IPv4 input transparently),
  reconstructing the same `direction = in/out` semantics that
  `traffic_by_ip` exposes natively.

## [1.4.2] - 2026-04-08

### Added
- **Admin > Alert Rules — create form**. The Rules tab now has an "Add rule"
  button next to the title. The form switches its threshold inputs depending
  on the selected rule type (e.g. amplification asks for `min unique sources`
  AND `min sustained bps`, syn_flood asks for `pps` only) and shows a short
  inline description for each type. Covers all 9 rule types including the new
  `icmp_flood` / `udp_flood` / `connection_flood` from v1.4.0.

### Fixed
- **`/flows/search` returned HTTP 500** as soon as any filter was provided.
  Same family of bug as the `/top/port` regression in v1.2.1: the SELECT
  aliased `min(ts) AS ts` (and unqualified column names like `src_ip`,
  `protocol`, ...), so ClickHouse resolved `ts` in the WHERE clause as the
  aggregated alias and threw `Aggregate function min(ts) AS ts is found in
  WHERE in query`. Added a `flows_log f` table alias and qualified every
  column reference in the WHERE/GROUP BY clauses. Validated end-to-end against
  the production `flows_log` table.
- **Admin > Alert Rules — threshold display**. When a rule had both
  `threshold_bps` and `threshold_count` set (the v1.4.0 amplification default,
  for instance, has `100 Mbps` floor + `10000` unique sources), the cell
  rendered them as one concatenated string (`100 Mbps10 000`). Each populated
  threshold now appears on its own line with a unit suffix (`srcs` /
  `ports` / `flows`) so the meaning of each value is unambiguous.
- **Live Threats summary cards — vertical baseline**. The CRITICAL / WARN / OK
  cards used a single `CardContent` with the title and icon packed into a
  flex row at the top, which produced inconsistent vertical positioning vs.
  cards built with the standard `CardHeader > CardTitle` pattern (Top
  Protocols, etc.). Refactored to use `CardHeader + CardContent` so the title
  baseline lines up with every other card on the page.
- **Dashboard — IPv4/IPv6 traffic-by-link card titles**. Same root cause as
  the Live Threats fix: the chart titles were rendered as inline `<h3>`
  inside `LinkTrafficChart` (whose parent was a bare `CardContent`), which
  put them at a different vertical baseline than every other card. Moved the
  titles into proper `CardHeader > CardTitle` and dropped the `title` prop
  from the chart inside the cards.

## [1.4.1] - 2026-04-08

### Added
- Show reverse DNS (`IPWithPTR`) next to each destination on the Live Threats
  page, matching how Top IP / Flow Search / IP Detail render addresses.

## [1.4.0] - 2026-04-08

### Added — Alert engine improvements

- **Three new rule types** (no schema migration required — `rule_type` is a
  `LowCardinality(String)`):
  - `icmp_flood` — high pps of ICMP (proto 1) to a single destination
  - `udp_flood` — high pps of UDP (proto 17) to a single destination, e.g. DNS
    query flood / NTP query flood signatures
  - `connection_flood` — high `flow_count` per destination regardless of
    bytes/packets, catches Slowloris-class connection-rate abuse and half-open
    scans that slip past `volume_in` and `syn_flood`

- **Top source IP enrichment** on every triggered alert. The engine now does a
  bounded `flows_raw` lookup (5 sources max, time-windowed, only on actual
  violations) and stores the result in the alert `details.top_sources` JSON
  field. Operators no longer need to run a separate flow search to figure out
  *who* is hitting the target.

- **Bandwidth floor on `amplification`** rules. `ThresholdBps` is now reused
  as a "minimum sustained bps" filter. Without it, every scanner that touches
  one of our IPs from many sources at trivial volume produced a constant
  amplification false positive. Default seeded amplification rule now requires
  ≥ 100 Mbps as well as 10k unique sources.

- **Cooldown map cleanup loop** — a new background goroutine prunes
  `(rule_id, target_ip)` cooldown entries older than 1 hour every 5 minutes.
  Without this the in-memory map grew unboundedly: every unique attacker IP
  that ever fired a rule kept an entry forever.

- **Default rules expanded from 6 to 10**. New seeded rules:
  - "Connection-rate flood" (`connection_flood`, 200k flows / 60s, warning)
  - "ICMP flood" (`icmp_flood`, 20k pps / 60s, warning)
  - "UDP flood" (`udp_flood`, 100k pps / 60s, warning)
  - "Sustained outbound exfiltration" (`volume_out`, 50 Mbps / 5 min / 30 min
    cooldown, info — slow exfil signature distinct from the existing
    high-volume outbound rule)

  The existing "Reflection/amplification attack" rule was tightened to require
  ≥ 100 Mbps in addition to 10k unique sources.

  Default rules are only seeded on first startup (when `alert_rules` is
  empty). Existing installations keep their tuned rules unchanged — operators
  who want the new defaults can either delete an existing rule and let
  `EnsureDefaultRules` reseed, or recreate them by hand from the Admin UI.

### Tests
- New unit tests for `icmp_flood` / `udp_flood` (`EvalProtocolFlood` routing),
  `connection_flood`, and `cleanupCooldown`.

## [1.3.0] - 2026-04-08

### Added
- **Live Threats page** (`/live`, gated by `FEATURE_ALERTS`) — pre-trigger view
  of the top inbound destinations from `traffic_by_dst_1min`. Shows real-time
  bps, pps, SYN/sec and unique source IP counts, evaluated against every
  active alert rule. Each row gets a status (`ok` / `warn ≥50%` / `critical
  ≥100%`) and the name of the closest matching rule, so operators can spot a
  building DDoS *before* the rule actually fires. Auto-refreshes every 10s
  with selectable window (1m / 5m / 15m / 1h).
- New API endpoint: `GET /api/v1/threats/live?window=300&limit=50`
- New `LiveThreats` store query: a single aggregating SQL pass over
  `traffic_by_dst_1min` with the local-prefix filter.

### Fixed
- **Alert engine never matched IPv4 destinations**: `buildCIDRFilter` was
  building expressions of the form
  `isIPAddressInRange(toString(dst_ip), '192.0.2.0/24')`, but ClickHouse
  stores IPv4 in `IPv6` columns and `toString()` returns the IPv4-mapped form
  (`::ffff:192.0.2.10`). `isIPAddressInRange("::ffff:192.0.2.10", "192.0.2.0/24")`
  returns `0`, so every alert rule that fed `localPrefixes` (i.e. all of them)
  silently dropped every IPv4 row and could never trigger on IPv4 traffic.

  The helper now normalizes any input CIDR to the IPv6-mapped equivalent
  before passing it to ClickHouse: `1.2.3.0/24` → `::ffff:1.2.3.0/120`
  (24 + 96 host bits). IPv6 CIDRs are passed through unchanged. Bare IPs are
  expanded to `/128`. This restores volume_in / syn_flood / amplification /
  port_scan / volume_out evaluations on the IPv4 side, and is also what the
  new `LiveThreats` query depends on.

## [1.2.2] - 2026-04-08

### Fixed
- OIDC role mapping: every Azure AD user was being mapped to `viewer` because
  the callback only recognised the literal role names `admin` / `admins`. The
  Azure AD App Role used in production is named `Admin.All`, so no user had the
  admin role and all `/admin/{rules,webhooks,audit}` requests returned 403.
  The callback now grants admin to any user whose `roles` (or `groups`) claim
  contains `Admin.All`.

  After upgrading, **existing sessions keep their old role until the user logs
  out and back in** — the role is captured at session creation time.

## [1.2.1] - 2026-04-08

### Fixed
- `/top/port` returned HTTP 500 (`Unknown identifier 't.direction'`) whenever the
  frontend passed a `direction` filter. `TopPorts` and `TopProtocols` were calling
  the shared `buildDirectionFilter` / `buildLinkFilter` helpers, which emit
  `t.direction` and `t.link_tag`, but their `FROM traffic_by_port` clause did not
  define an alias. Added the missing `t` alias and qualified the columns
  consistently in both queries.
- `migrations/000008_hot_aggregates.up.sql`: replaced infix bitwise `&` with
  `bitAnd()` (ClickHouse SQL has no `&` operator) and qualified the column in the
  `sumIf(packets * sampling_rate, ...)` argument as `flows_raw.packets` so that
  ClickHouse no longer interprets it as a reference to the `AS packets` alias of
  the surrounding `sum()` (which produced `ILLEGAL_AGGREGATION`). Existing
  installations applied via the docker-entrypoint init mechanism are unaffected;
  fresh deploys (or sites that apply migration 000008 manually post v1.2.0) need
  this fix to create `traffic_by_dst_1min_mv`.

## [1.2.0] - 2026-04-08

### Added — Optional features (off by default, behind feature flags)
- **`FEATURE_FLOW_SEARCH`** — Forensic flow log: keeps full per-tuple flow records (src/dst IP+port, protocol, TCP flags) in `flows_log` for 180 days. Includes:
  - `/flows/search` API with filters for src/dst IP (single or CIDR), AS, protocol, port, link, min bytes, IP version, time range
  - CSV export with hard cap at 100k rows
  - `/flows/timeseries` drill-down endpoint
  - "Flow Search" page in the UI with comprehensive filter form
  - "View flows" button on IP Detail and AS Detail pages (cross-page drill-down)
  - Bloom-filter skip indexes on `src_ip`/`dst_ip` for fast forensic queries
- **`FEATURE_PORT_STATS`** — Aggregated port-level statistics:
  - `/top/protocol` and `/top/port` endpoints
  - "Top Protocols" and "Top Ports" UI pages with direction toggle, protocol filter, service name resolution
  - `traffic_by_port` table (5-min buckets, 1-year retention)
- **`FEATURE_ALERTS`** — DDoS detection engine + Alerts dashboard:
  - Background goroutine in the collector evaluating configurable rules every 30s
  - Built-in rule types: `volume_in`, `volume_out`, `syn_flood`, `amplification`, `port_scan`
  - Hot pre-aggregated tables (`traffic_by_dst_1min`, `traffic_by_src_1min`) with HyperLogLog sketches for unique source/port counting
  - Default rules seeded on first startup (high inbound, critical inbound, SYN flood, amplification, port scan, high outbound)
  - LOCAL_AS prefix filter — only alerts on IPs in announced prefixes
  - Alert lifecycle: active → acknowledged → resolved with auto-resolve for stale alerts
  - In-memory cooldown tracker to avoid re-alert spam
  - "Alerts" UI page with severity summary cards, status tabs, per-alert actions
  - Alert badge in the header (auto-refresh every 30s, pulses red on critical)
  - Webhooks for Slack, Microsoft Teams, Discord, and generic JSON
  - Per-webhook minimum severity filter
  - BGP blackhole stub (`internal/bgp/`) — `NoopBlocker` ships in phase 1, ExaBGP/GoBGP backends planned for phase 2
  - Audit log (`audit_log` table) of all sensitive actions with user, IP, action, params, result
- **Admin UI** — unified `/admin` page with tabs for Links / Alert Rules / Webhooks / Audit Log, all gated by feature flags and admin role

### Added
- Flow collector: NetFlow v5, v9, IPFIX, sFlow v5 parsing
- ClickHouse storage with materialized views for traffic aggregation
- REST API with endpoints for top AS/IP/prefix, time series, search
- React frontend with dark-first NOC-inspired theme
- OIDC authentication with PKCE and RBAC (admin/viewer)
- CSRF protection (double-submit cookie)
- IP x AS cross-reference queries
- Docker Compose setup for dev and production
- Multi-arch Docker images (amd64 + arm64) published to GHCR
- CI pipeline (Go lint/test/build, frontend lint/typecheck/build, Docker)
- Release workflow with auto changelog and binary artifacts
- Dependabot for Go, npm, Docker, and GitHub Actions
- Security hardening: rate limiting, input validation, security headers
