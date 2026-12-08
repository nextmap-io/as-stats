import { describe, expect, it } from "vitest"
import { legendColors, linkLegend, parseGraphsLimit, stackExtent, versionShares } from "./asGraphs"
import type { ASTrafficByIPVersion, LinkTimeSeries } from "./types"

const pt = (t: string, bi: number, bo: number, pi?: number, po?: number) => ({
  t,
  bytes_in: bi,
  bytes_out: bo,
  packets_in: pi,
  packets_out: po,
})
const ls = (tag: string, points: ReturnType<typeof pt>[]): LinkTimeSeries => ({ link_tag: tag, description: "", points })
const row = (asn: number, v4: LinkTimeSeries[], v6: LinkTimeSeries[]): ASTrafficByIPVersion => ({
  as_number: asn,
  as_name: "",
  bytes: 0,
  bytes_v4: 0,
  bytes_v6: 0,
  series_v4: v4,
  series_v6: v6,
})

describe("parseGraphsLimit", () => {
  it("defaults to 50 and clamps to 1–50", () => {
    expect(parseGraphsLimit(null)).toBe(50)
    expect(parseGraphsLimit("")).toBe(50)
    expect(parseGraphsLimit("10")).toBe(10)
    expect(parseGraphsLimit("1")).toBe(1)
    expect(parseGraphsLimit("200")).toBe(50)
    expect(parseGraphsLimit("0")).toBe(50)
    expect(parseGraphsLimit("-4")).toBe(50)
    expect(parseGraphsLimit("2.5")).toBe(50)
    expect(parseGraphsLimit("abc")).toBe(50)
  })
})

describe("linkLegend", () => {
  const palette = ["p0", "p1", "p2", "p3"]
  const links = [
    { tag: "transit-a", color: "", description: "Transit A" },
    { tag: "ix", color: "#123456", description: "" },
    { tag: "transit-b", color: "", description: "Transit B" },
  ]

  it("keeps a link's colour stable whatever the AS (config colour, else its config position)", () => {
    // AS 1 only uses transit-b: it must not take palette[0] because it is the
    // first series of that chart.
    const rows = [row(1, [ls("transit-b", [])], []), row(2, [ls("ix", [])], [ls("transit-a", [])])]
    const legend = linkLegend(rows, links, palette)
    expect(legend).toEqual([
      { tag: "transit-a", label: "Transit A", color: "p0" },
      { tag: "ix", label: "ix", color: "#123456" },
      { tag: "transit-b", label: "Transit B", color: "p2" },
    ])
    expect(legendColors(legend)).toEqual({ "transit-a": "p0", ix: "#123456", "transit-b": "p2" })
  })

  it("lists only links with traffic, unknown tags last and sorted", () => {
    const rows = [row(1, [ls("zz", []), ls("transit-b", [])], [ls("aa", [])])]
    expect(linkLegend(rows, links, palette).map((e) => [e.tag, e.color])).toEqual([
      ["transit-b", "p2"],
      ["aa", "p3"],
      ["zz", "p0"],
    ])
  })

  it("works before the link config has loaded", () => {
    const rows = [row(1, [ls("b", [])], [ls("a", [])])]
    expect(linkLegend(rows, [], palette).map((e) => e.color)).toEqual(["p0", "p1"])
  })
})

describe("stackExtent", () => {
  const v4 = [
    ls("a", [pt("t1", 100, 10, 1, 1), pt("t2", 300, 20, 3, 2)]),
    ls("b", [pt("t1", 50, 40, 5, 4)]),
  ]
  const v6 = [ls("a", [pt("t1", 200, 5, 2, 9)])]

  it("stacks links per bucket and keeps the largest bucket per direction", () => {
    // t1: up 150, down 50; t2: up 300, down 20.
    expect(stackExtent([v4], "bytes")).toEqual({ up: 300, down: 50 })
  })

  it("does not stack across IP versions: each list is its own chart", () => {
    expect(stackExtent([v4, v6], "bytes")).toEqual({ up: 300, down: 50 })
    expect(stackExtent([v4, v6], "packets")).toEqual({ up: 6, down: 9 })
  })

  it("is zero for empty input and missing packet counts", () => {
    expect(stackExtent([], "bytes")).toEqual({ up: 0, down: 0 })
    expect(stackExtent([[ls("a", [pt("t1", 1, 1)])]], "packets")).toEqual({ up: 0, down: 0 })
  })
})

describe("versionShares", () => {
  it("is the share of the AS total, unknown-version rows included in the total", () => {
    expect(versionShares({ bytes: 1000, bytes_v4: 600, bytes_v6: 300 })).toEqual({ v4: 60, v6: 30 })
    expect(versionShares({ bytes: 0, bytes_v4: 0, bytes_v6: 0 })).toEqual({ v4: 0, v6: 0 })
  })
})
