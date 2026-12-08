import { useMemo } from "react"
import { Link, useSearchParams } from "react-router-dom"
import { useLinkConfigs, useTopASTrafficByIPVersion } from "@/hooks/useApi"
import { useFilters } from "@/hooks/useFilters"
import { useUnit } from "@/hooks/useUnit"
import { useChartColors } from "@/hooks/useChartColors"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Segmented } from "@/components/ui/segmented"
import { ChartSkeleton } from "@/components/ui/skeleton"
import { QueryBoundary } from "@/components/QueryBoundary"
import { LazyMount } from "@/components/LazyMount"
import { ASRef } from "@/components/ASRef"
import { LinkTrafficChart } from "@/components/charts/LinkTrafficChart"
import { asDisplayName } from "@/lib/asn"
import { stepSecondsOf } from "@/lib/rate"
import {
  AS_GRAPHS_DEFAULT_LIMIT,
  AS_GRAPHS_LIMITS,
  legendColors,
  linkLegend,
  parseGraphsLimit,
  stackExtent,
  versionShares,
  type LinkLegendEntry,
} from "@/lib/asGraphs"
import type { ASTrafficByIPVersion, LinkTimeSeries } from "@/lib/types"

const CHART_HEIGHT = 150
const LIMIT_OPTIONS = AS_GRAPHS_LIMITS.map((n) => ({ value: String(n), label: String(n) }))

/**
 * Top AS graphs: the top networks ranked once on all their traffic, each with
 * its IPv4 and IPv6 traffic side by side, stacked and coloured by the link it
 * took. Both charts of a row share one scale; every chart shares the window.
 */
export function ASGraphs() {
  const { filters, filterSearch, setFilter, timeBounds: pageBounds } = useFilters()
  const [searchParams] = useSearchParams()
  const limit = parseGraphsLimit(searchParams.get("limit"))
  const query = useTopASTrafficByIPVersion({ ...filters, limit, offset: undefined, metric: undefined })
  const links = useLinkConfigs()
  const chartColors = useChartColors()

  const rows = useMemo(() => query.data?.data ?? [], [query.data])
  const meta = query.data?.meta
  const metaFrom = meta?.from
  const metaTo = meta?.to
  const legend = useMemo(() => linkLegend(rows, links, chartColors.series), [rows, links, chartColors.series])
  const colors = useMemo(() => legendColors(legend), [legend])

  // The window the server read (whole buckets), so no chart shows the still
  // filling bucket as a drop to zero.
  const bounds = useMemo(() => {
    const from = metaFrom ? Date.parse(metaFrom) : NaN
    const to = metaTo ? Date.parse(metaTo) : NaN
    return Number.isFinite(from) && Number.isFinite(to) && to > from ? { from, to } : pageBounds
  }, [metaFrom, metaTo, pageBounds])
  const windowSeconds = Math.max(1, Math.round((bounds.to - bounds.from) / 1000))
  const step = stepSecondsOf(meta, windowSeconds)

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-2">
        <h1 className="text-2xl font-semibold">AS graphs</h1>
        <Link
          to={`/top/as${filterSearch}`}
          className="text-[13px] text-foreground-secondary underline underline-offset-2 hover:text-foreground"
        >
          Top AS table
        </Link>
      </div>

      <Card className="overflow-visible">
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <CardTitle>Top networks, IPv4 and IPv6 by link</CardTitle>
            <Segmented
              label="Networks shown"
              options={LIMIT_OPTIONS}
              value={String(limit)}
              onChange={(v) => setFilter("limit", Number(v) === AS_GRAPHS_DEFAULT_LIMIT ? undefined : v)}
            />
          </div>
          <p className="text-[13px] text-muted-foreground">
            Ranked on IPv4 and IPv6 together. Inbound above the line, outbound below; the two charts of a
            network share one scale.{filters.link ? ` Link ${filters.link} only.` : ""}
          </p>
          {legend.length > 0 && <Legend entries={legend} />}
        </CardHeader>
        <CardContent>
          <QueryBoundary
            query={query}
            isEmpty={(d) => !d.data?.length}
            skeleton={<ChartSkeleton height={CHART_HEIGHT * 2} />}
          >
            {() => (
              <ol>
                {rows.map((r, i) => (
                  <ASRow
                    key={r.as_number}
                    rank={i + 1}
                    row={r}
                    filterSearch={filterSearch}
                    colors={colors}
                    bounds={bounds}
                    step={step}
                    windowSeconds={windowSeconds}
                  />
                ))}
              </ol>
            )}
          </QueryBoundary>
        </CardContent>
      </Card>
    </div>
  )
}

function Legend({ entries }: { entries: LinkLegendEntry[] }) {
  return (
    <ul className="flex flex-wrap gap-x-4 gap-y-1" aria-label="Links">
      {entries.map((e) => (
        <li key={e.tag} className="flex items-center gap-1.5 text-[13px] text-muted-foreground">
          <span aria-hidden className="inline-block h-2.5 w-3.5 rounded-[1px]" style={{ backgroundColor: e.color }} />
          {e.label}
        </li>
      ))}
    </ul>
  )
}

function ASRow({
  rank,
  row,
  filterSearch,
  colors,
  bounds,
  step,
  windowSeconds,
}: {
  rank: number
  row: ASTrafficByIPVersion
  filterSearch: string
  colors: Record<string, string>
  bounds: { from: number; to: number }
  step: number
  windowSeconds: number
}) {
  const { formatTraffic } = useUnit()
  const shares = versionShares(row)
  // One scale for the row: the larger of the two charts' stacked extents.
  const yExtents = useMemo(
    () => ({
      bytes: stackExtent([row.series_v4, row.series_v6], "bytes"),
      packets: stackExtent([row.series_v4, row.series_v6], "packets"),
    }),
    [row],
  )

  return (
    <li className="border-t border-border py-4 first:border-t-0 first:pt-1">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <span className="w-6 text-right tabular-nums text-muted-foreground">{rank}</span>
        <ASRef
          asn={row.as_number}
          search={filterSearch}
          className="font-semibold text-primary hover:underline"
          groupClassName="font-semibold text-foreground"
        />
        <span className="min-w-0 truncate text-muted-foreground">{asDisplayName(row.as_number, row.as_name)}</span>
        <span className="ml-auto tabular-nums">{formatTraffic(row.bytes, windowSeconds)}</span>
        <span className="text-[13px] tabular-nums text-muted-foreground">
          IPv4 {shares.v4.toFixed(0)}% · IPv6 {shares.v6.toFixed(0)}%
        </span>
      </div>
      <div className="mt-2 grid gap-x-8 gap-y-4 lg:grid-cols-2">
        <VersionChart label="IPv4" series={row.series_v4} colors={colors} bounds={bounds} step={step} yExtents={yExtents} />
        <VersionChart label="IPv6" series={row.series_v6} colors={colors} bounds={bounds} step={step} yExtents={yExtents} />
      </div>
    </li>
  )
}

function VersionChart({
  label,
  series,
  colors,
  bounds,
  step,
  yExtents,
}: {
  label: string
  series: LinkTimeSeries[]
  colors: Record<string, string>
  bounds: { from: number; to: number }
  step: number
  yExtents: { bytes: { up: number; down: number }; packets: { up: number; down: number } }
}) {
  return (
    <figure className="min-w-0">
      <figcaption className="mb-1 text-[13px] text-foreground-secondary">{label}</figcaption>
      {series.length === 0 ? (
        <div
          style={{ height: CHART_HEIGHT }}
          className="flex items-center justify-center border-y border-dashed border-border text-[13px] text-muted-foreground"
        >
          No {label} traffic on a configured link in this window
        </div>
      ) : (
        <LazyMount height={CHART_HEIGHT}>
          <LinkTrafficChart
            series={series}
            height={CHART_HEIGHT}
            linkColors={colors}
            hideLegend
            timeBounds={bounds}
            stepSeconds={step}
            yExtents={yExtents}
          />
        </LazyMount>
      )}
    </figure>
  )
}
