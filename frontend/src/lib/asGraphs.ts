import type { ASTrafficByIPVersion, LinkConfig, LinkTimeSeries } from "./types"

/** Row counts offered on the AS graphs page; the API caps at 50. */
export const AS_GRAPHS_LIMITS = [10, 25, 50] as const
export const AS_GRAPHS_DEFAULT_LIMIT = 50

/** Reads `?limit=`: a whole number in 1–50, 50 otherwise. */
export function parseGraphsLimit(v: string | null | undefined): number {
  const n = Number(v)
  if (!v || !Number.isInteger(n) || n < 1) return AS_GRAPHS_DEFAULT_LIMIT
  return Math.min(n, AS_GRAPHS_DEFAULT_LIMIT)
}

export interface LinkLegendEntry {
  tag: string
  label: string
  color: string
}

/**
 * linkLegend gives every link one colour for the whole page, so a link is the
 * same colour in all 100 charts: the operator's `links.color` when set, else
 * the palette entry of the link's position among the configured links (in the
 * order the API lists them). Tags present in the data but not configured come
 * after, sorted. Only links that carry traffic in `rows` are listed.
 */
export function linkLegend(
  rows: readonly ASTrafficByIPVersion[],
  links: readonly Pick<LinkConfig, "tag" | "color" | "description">[],
  palette: readonly string[],
): LinkLegendEntry[] {
  const seen = new Set<string>()
  for (const r of rows) {
    for (const s of [...r.series_v4, ...r.series_v6]) seen.add(s.link_tag)
  }
  const configured = new Map<string, number>()
  links.forEach((l, i) => {
    if (!configured.has(l.tag)) configured.set(l.tag, i)
  })
  const extra = [...seen].filter((t) => !configured.has(t)).sort()
  const entries: LinkLegendEntry[] = []
  for (const l of links) {
    if (!seen.has(l.tag) || entries.some((e) => e.tag === l.tag)) continue
    const i = configured.get(l.tag)!
    entries.push({ tag: l.tag, label: l.description || l.tag, color: l.color || pick(palette, i) })
  }
  extra.forEach((tag, j) => {
    entries.push({ tag, label: tag, color: pick(palette, links.length + j) })
  })
  return entries
}

function pick(palette: readonly string[], i: number): string {
  return palette.length ? palette[i % palette.length] : ""
}

/** Tag → colour map for LinkTrafficChart's `linkColors`. */
export function legendColors(legend: readonly LinkLegendEntry[]): Record<string, string> {
  return Object.fromEntries(legend.map((e) => [e.tag, e.color]))
}

export type ExtentKind = "bytes" | "packets"

/** Largest stacked value per bucket, above (in) and below (out) the axis. */
export interface StackExtent {
  up: number
  down: number
}

/**
 * stackExtent is the extent of a stacked per-link chart: for each bucket, the
 * sum over links of inbound (up) and of outbound (down), maximised over
 * buckets. Computing it over both IP versions of an AS gives its two charts
 * one scale, so IPv4 and IPv6 compare at a glance.
 */
export function stackExtent(lists: readonly (readonly LinkTimeSeries[])[], kind: ExtentKind): StackExtent {
  const result: StackExtent = { up: 0, down: 0 }
  for (const list of lists) {
    // Buckets are summed per list (one chart), then maximised across lists.
    const up = new Map<string, number>()
    const down = new Map<string, number>()
    for (const s of list) {
      for (const p of s.points) {
        const i = kind === "packets" ? (p.packets_in ?? 0) : p.bytes_in
        const o = kind === "packets" ? (p.packets_out ?? 0) : p.bytes_out
        up.set(p.t, (up.get(p.t) ?? 0) + i)
        down.set(p.t, (down.get(p.t) ?? 0) + o)
      }
    }
    for (const v of up.values()) result.up = Math.max(result.up, v)
    for (const v of down.values()) result.down = Math.max(result.down, v)
  }
  return result
}

/** Share of each IP version in the AS total, in percent (0 when unknown). */
export function versionShares(row: Pick<ASTrafficByIPVersion, "bytes" | "bytes_v4" | "bytes_v6">): { v4: number; v6: number } {
  if (!row.bytes) return { v4: 0, v6: 0 }
  return { v4: (row.bytes_v4 / row.bytes) * 100, v6: (row.bytes_v6 / row.bytes) * 100 }
}
