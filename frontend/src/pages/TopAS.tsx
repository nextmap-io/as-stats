import { useMemo } from "react"
import { Link, useSearchParams } from "react-router-dom"
import { useTopAS } from "@/hooks/useApi"
import { useFilters } from "@/hooks/useFilters"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { QueryBoundary } from "@/components/QueryBoundary"
import { DataTable, PercentBar, type Column } from "@/components/DataTable"
import { ExportButton, type ExportColumn } from "@/components/ExportButton"
import { MetricToggle } from "@/components/MetricToggle"
import { ViewToggle } from "@/components/ViewToggle"
import { asView } from "@/lib/view"
import { TopNViz, type VizDatum } from "@/components/charts/TopNViz"
import { asMetric, metricValue } from "@/lib/metric"
import { RatioBar, AsymmetryBadge } from "@/components/Asymmetry"
import { formatNumber, formatBytes, cn } from "@/lib/utils"
import { useUnit } from "@/hooks/useUnit"
import { countryFlag, hasCountry } from "@/lib/countries"
import { asDisplayName, asPath, isPrivateASGroup, PRIVATE_AS_GROUP_NAME, ourView } from "@/lib/asn"
import { ASRef } from "@/components/ASRef"
import type { ASTraffic } from "@/lib/types"

export function TopAS() {
  const { filters, setFilter, periodSeconds, filterSearch } = useFilters()
  const { formatTraffic } = useUnit()
  const [searchParams] = useSearchParams()
  const view = asView(searchParams.get("view"))
  const query = useTopAS({ ...filters, limit: 50 })
  const rows = query.data?.data ?? []

  const offset = filters.offset || 0
  const metric = asMetric(filters.metric)
  // Percent reflects the active metric (F1). Bytes keeps the server-computed
  // global pct; packets/flows have no server total, so we compute the share of
  // the currently shown rows.
  const metricTotal = rows.reduce((s, r) => s + metricValue(r, metric), 0)

  const columns = useMemo<Column<ASTraffic>[]>(() => {
    const metricCell = (m: typeof metric) =>
      cn(metric === m ? "text-foreground font-medium" : "text-muted-foreground")
    const metricHeader = (m: typeof metric) => (metric === m ? "text-primary" : undefined)
    return [
      {
        key: "rank",
        header: "#",
        className: "text-muted-foreground w-6",
        render: (_row, i) => offset + i + 1,
      },
      {
        key: "as_number",
        header: "ASN",
        sortable: true,
        render: (as) => (
          <ASRef
            asn={as.as_number}
            search={filterSearch}
            prefix={false}
            className="text-primary hover:underline"
          />
        ),
      },
      {
        key: "as_name",
        header: "Name",
        sortable: true,
        className: "truncate max-w-64",
        render: (as) => (
          <span className="inline-flex items-center gap-1.5">
            {hasCountry(as.country) && (
              <span aria-hidden title={as.country} className="leading-none">
                {countryFlag(as.country)}
              </span>
            )}
            <span className="truncate">{asDisplayName(as.as_number, as.as_name)}</span>
          </span>
        ),
      },
      {
        key: "bytes",
        header: "Traffic",
        align: "right",
        numeric: true,
        sortable: true,
        headerClassName: metricHeader("bytes"),
        render: (as) => formatTraffic(as.bytes, periodSeconds, as.packets),
      },
      {
        key: "packets",
        header: "Packets",
        align: "right",
        numeric: true,
        sortable: true,
        hideOnMobile: true,
        className: metricCell("packets"),
        headerClassName: metricHeader("packets"),
        render: (as) => formatNumber(as.packets),
      },
      {
        key: "flows",
        header: "Flows",
        align: "right",
        numeric: true,
        sortable: true,
        hideOnMobile: true,
        className: metricCell("flows"),
        headerClassName: metricHeader("flows"),
        render: (as) => formatNumber(as.flows),
      },
      {
        key: "avg_pkt_size",
        header: "Avg Pkt",
        align: "right",
        numeric: true,
        sortable: true,
        hideOnMobile: true,
        className: "text-muted-foreground",
        render: (as) => formatBytes(as.avg_pkt_size || 0),
      },
      {
        key: "ratio",
        header: "In / out",
        align: "right",
        sortable: true,
        hideOnMobile: true,
        sortValue: (as) => as.ratio ?? 0,
        // From your side: in = received from this AS (see ourView).
        render: (as) => {
          const v = ourView(as)
          return <RatioBar bytesIn={v.inBytes} bytesOut={v.outBytes} />
        },
      },
      {
        key: "class",
        header: "Class",
        align: "center",
        sortable: true,
        hideOnMobile: true,
        sortValue: (as) => as.ratio ?? 0,
        render: (as) => <AsymmetryBadge cls={as.class} />,
      },
      {
        key: "pct",
        header: "%",
        align: "right",
        sortable: true,
        sortValue: (as) => metricValue(as, metric),
        render: (as) => (
          <PercentBar
            pct={
              metric === "bytes"
                ? as.pct || 0
                : metricTotal > 0
                  ? (metricValue(as, metric) / metricTotal) * 100
                  : 0
            }
          />
        ),
      },
    ]
  }, [offset, filterSearch, formatTraffic, periodSeconds, metric, metricTotal])

  const exportColumns: ExportColumn<ASTraffic>[] = [
    { key: "as_number", header: "ASN", value: (r) => r.as_number },
    { key: "as_name", header: "Name", value: (r) => r.as_name },
    { key: "country", header: "Country", value: (r) => r.country ?? "" },
    { key: "bytes", header: "Bytes", value: (r) => r.bytes },
    { key: "packets", header: "Packets", value: (r) => r.packets },
    { key: "flows", header: "Flows", value: (r) => r.flows },
    { key: "avg_pkt_size", header: "Avg Pkt Size", value: (r) => Math.round(r.avg_pkt_size || 0) },
    { key: "bytes_in", header: "Bytes in (received from the AS)", value: (r) => ourView(r).inBytes },
    { key: "bytes_out", header: "Bytes out (sent to the AS)", value: (r) => ourView(r).outBytes },
    { key: "ratio", header: "Out/In Ratio", value: (r) => (r.ratio ?? 0).toFixed(3) },
    { key: "class", header: "Class", value: (r) => r.class ?? "" },
    { key: "pct", header: "Percent", value: (r) => r.pct },
  ]

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-2">
        <h1 className="text-2xl font-semibold">Top AS</h1>
        <Link
          to={`/top/as/graphs${filterSearch}`}
          className="text-[13px] text-foreground-secondary underline underline-offset-2 hover:text-foreground"
        >
          IPv4 / IPv6 graphs by link
        </Link>
      </div>

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <CardTitle>Networks by traffic</CardTitle>
            <div className="flex flex-wrap items-center gap-2">
              <ViewToggle />
              <MetricToggle value={metric} onChange={(v) => setFilter("metric", v)} />
              <ExportButton rows={rows} columns={exportColumns} filename="top-as" />
            </div>
          </div>
        </CardHeader>
        <CardContent>
          <QueryBoundary query={query} isEmpty={(d) => !d.data?.length} loadingCols={10}>
            {(data) =>
              view !== "table" ? (
                <TopNViz
                  view={view}
                  data={data.data.map<VizDatum>((as) => ({
                    name: isPrivateASGroup(as.as_number)
                      ? PRIVATE_AS_GROUP_NAME
                      : `AS${as.as_number}${as.as_name ? ` ${as.as_name}` : ""}`,
                    value: metricValue(as, metric),
                    path: asPath(as.as_number, filterSearch),
                  }))}
                  formatValue={(v) => (metric === "bytes" ? formatTraffic(v, periodSeconds) : formatNumber(v))}
                  label={`Top autonomous systems by ${metric}`}
                />
              ) : (
              <>
                <DataTable rows={data.data} columns={columns} rowKey={(as) => as.as_number} />

                {/* Pagination */}
                <div className="flex items-center justify-between mt-4 pt-4 border-t border-border">
                  <button
                    disabled={!filters.offset || filters.offset === 0}
                    onClick={() => setFilter("offset", String(Math.max(0, offset - 50)))}
                    className="px-3 py-1.5 text-sm border border-input rounded hover:bg-accent disabled:opacity-40"
                  >
                    Previous
                  </button>
                  <span className="text-sm text-muted-foreground">
                    Showing {offset + 1}–{offset + data.data.length}
                  </span>
                  <button
                    disabled={data.data.length < 50}
                    onClick={() => setFilter("offset", String(offset + 50))}
                    className="px-3 py-1.5 text-sm border border-input rounded hover:bg-accent disabled:opacity-40"
                  >
                    Next
                  </button>
                </div>
              </>
              )
            }
          </QueryBoundary>
        </CardContent>
      </Card>
    </div>
  )
}
