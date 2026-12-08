// @vitest-environment jsdom

import { cloneElement, isValidElement, type ReactElement, type ReactNode } from "react"
import { act, cleanup, render } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { UnitProvider, useUnitState } from "@/hooks/useUnit"
import { PRIVATE_AS_GROUP, PRIVATE_AS_GROUP_NAME } from "@/lib/asn"
import type { ASTrafficByIPVersion, LinkConfig, LinkTimeSeries } from "@/lib/types"
import { ASGraphs } from "./ASGraphs"

// Fixed-size charts: jsdom has no layout, so ResponsiveContainer would render
// nothing.
vi.mock("recharts", async (importOriginal) => {
  const mod = await importOriginal<typeof import("recharts")>()
  return {
    ...mod,
    ResponsiveContainer: ({ children, height }: { children: ReactNode; height?: number }) =>
      isValidElement(children)
        ? cloneElement(children as ReactElement<{ width: number; height: number }>, { width: 600, height: Number(height) || 150 })
        : null,
  }
})

const { state, META } = vi.hoisted(() => ({
  state: { rows: [], links: [] } as { rows: ASTrafficByIPVersion[]; links: LinkConfig[] },
  META: { from: "2026-10-01T00:00:00Z", to: "2026-10-02T00:00:00Z", limit: 50, step_seconds: 300 },
}))

vi.mock("@/hooks/useApi", () => ({
  useTopASTrafficByIPVersion: () => ({
    data: { data: state.rows, meta: META },
    isLoading: false,
    isError: false,
    error: null,
  }),
  useLinkConfigs: () => state.links,
}))

function Harness({ children }: { children: ReactNode }) {
  return <UnitProvider value={useUnitState()}>{children}</UnitProvider>
}

function series(tag: string, buckets: number, scale = 1): LinkTimeSeries {
  const start = Date.parse(META.from)
  return {
    link_tag: tag,
    description: "",
    points: Array.from({ length: buckets }, (_, i) => ({
      t: new Date(start + i * 300_000).toISOString(),
      bytes_in: (1000 + ((i * 37) % 500)) * scale,
      bytes_out: (400 + ((i * 11) % 300)) * scale,
      packets_in: 10 * scale,
      packets_out: 4 * scale,
    })),
  }
}

function asRow(asn: number, name: string, v4: LinkTimeSeries[], v6: LinkTimeSeries[]): ASTrafficByIPVersion {
  return { as_number: asn, as_name: name, bytes: 1000, bytes_v4: v4.length ? 600 : 0, bytes_v6: v6.length ? 400 : 0, series_v4: v4, series_v6: v6 }
}

const LINKS: LinkConfig[] = [
  { tag: "transit-a", router_ip: "", snmp_index: 1, description: "Transit A", capacity_mbps: 0, color: "#aa0000" },
  { tag: "ix", router_ip: "", snmp_index: 2, description: "IX", capacity_mbps: 0, color: "" },
]

function renderPage(path = "/top/as/graphs?period=24h") {
  return render(
    <Harness>
      <MemoryRouter initialEntries={[path]}>
        <ASGraphs />
      </MemoryRouter>
    </Harness>,
  )
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe("ASGraphs", () => {
  beforeEach(() => {
    state.links = LINKS
    state.rows = [
      asRow(64500, "ALPHA", [series("transit-a", 12), series("ix", 12)], [series("ix", 12)]),
      asRow(64501, "BRAVO", [], [series("transit-a", 12)]),
      asRow(PRIVATE_AS_GROUP, PRIVATE_AS_GROUP_NAME, [series("ix", 12)], []),
    ]
  })

  it("renders one row per AS with ranks, AS links carrying the window and both versions", () => {
    const { container } = renderPage()
    const items = container.querySelectorAll("ol > li")
    expect(items).toHaveLength(3)
    expect(items[0].textContent).toMatch(/^1AS64500ALPHA/)
    const link = items[0].querySelector("a[href^='/as/']")
    expect(link?.getAttribute("href")).toBe("/as/64500?period=24h")
    expect(items[0].querySelectorAll("figcaption")).toHaveLength(2)
    expect(items[0].querySelectorAll("svg.recharts-surface")).toHaveLength(2)
  })

  it("says so when an AS has no traffic for one version", () => {
    const { container } = renderPage()
    const bravo = container.querySelectorAll("ol > li")[1]
    expect(bravo.textContent).toContain("No IPv4 traffic on a configured link in this window")
    expect(bravo.querySelectorAll("svg.recharts-surface")).toHaveLength(1)
  })

  it("renders the private-use group without a detail link", () => {
    const { container } = renderPage()
    const group = container.querySelectorAll("ol > li")[2]
    expect(group.textContent).toContain(PRIVATE_AS_GROUP_NAME)
    expect(group.querySelector("a")).toBeNull()
  })

  it("shows one legend for the page, in link-config order with the configured colours", () => {
    const { getByRole } = renderPage()
    const legend = getByRole("list", { name: "Links" })
    expect(Array.from(legend.querySelectorAll("li")).map((li) => li.textContent)).toEqual(["Transit A", "IX"])
    const swatch = legend.querySelector("li span") as HTMLElement
    expect(swatch.style.backgroundColor).toBe("rgb(170, 0, 0)")
  })

  it("mounts charts only near the viewport when IntersectionObserver exists", () => {
    const observed: Element[] = []
    let notify: ((entries: { isIntersecting: boolean; target: Element }[]) => void)[] = []
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        cb: (entries: { isIntersecting: boolean; target: Element }[]) => void
        constructor(cb: (entries: { isIntersecting: boolean; target: Element }[]) => void) {
          this.cb = cb
          notify.push(cb)
        }
        observe(el: Element) {
          observed.push(el)
        }
        disconnect() {}
      },
    )
    const { container } = renderPage()
    expect(container.querySelectorAll("svg.recharts-surface")).toHaveLength(0)
    expect(observed).toHaveLength(4) // 2 + 1 + 1 non-empty charts
    act(() => notify[0]([{ isIntersecting: true, target: observed[0] }]))
    expect(container.querySelectorAll("svg.recharts-surface")).toHaveLength(1)
    notify = []
  })
})

// Opt-in render timing (not in CI): VITE_ASGRAPHS_PERF=1 npx vitest run src/pages/ASGraphs.test.tsx
describe.skipIf(!import.meta.env.VITE_ASGRAPHS_PERF)("ASGraphs render time", () => {
  it("50 ASes x 2 versions x 2 links x 288 buckets", () => {
    state.links = LINKS
    state.rows = Array.from({ length: 50 }, (_, i) =>
      asRow(65536 + i, `AS ${i}`, [series("transit-a", 288, 50 - i), series("ix", 288, 50 - i)], [
        series("transit-a", 288, 50 - i),
        series("ix", 288, 50 - i),
      ]),
    )
    const time = (label: string) => {
      const t0 = performance.now()
      const r = renderPage()
      const ms = performance.now() - t0
      const charts = r.container.querySelectorAll("svg.recharts-surface").length
      cleanup()
      console.log(`${label}: ${ms.toFixed(0)} ms, ${charts} charts mounted`)
      return ms
    }
    time("warm-up, all charts")
    const all = [time("all 100 charts"), time("all 100 charts")]
    // Lazy: only the first 3 rows (6 charts) intersect.
    let seen = 0
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        cb: (entries: { isIntersecting: boolean }[]) => void
        constructor(cb: (entries: { isIntersecting: boolean }[]) => void) {
          this.cb = cb
        }
        observe() {
          if (seen++ < 6) this.cb([{ isIntersecting: true }])
        }
        disconnect() {}
      },
    )
    const lazy = [0, 1].map(() => {
      seen = 0
      return time("lazy, first screen")
    })
    vi.unstubAllGlobals()
    expect(Math.min(...all)).toBeGreaterThan(0)
    expect(Math.min(...lazy)).toBeGreaterThan(0)
  }, 60_000)
})
