import { describe, expect, it } from "vitest"
import {
  LogBook,
  MAX_LINES,
  matches,
  type Filter,
  type LogRecord,
} from "./book"
import { markRuns } from "./highlight"

const sources = [
  { id: 1, label: "web", server: "web-1", title: "web on web-1", tone: 0 },
  {
    id: 2,
    label: "worker",
    server: "web-2",
    title: "worker on web-2",
    tone: 1,
  },
]
const at = (second: number) =>
  `2026-12-01T10:00:${String(second).padStart(2, "0")}.000000000Z`
const line = (second: number, m: string, s = "out") => ({ t: at(second), s, m })
const all: Filter = { query: "", stream: "both", hidden: new Set() }
const texts = (book: LogBook) =>
  book.lines.map((r) => r.segments.map((s) => s.text).join(""))

describe("LogBook", () => {
  it("keeps lines from every source in timestamp order", () => {
    const book = new LogBook(sources, {})
    book.apply({ source: 1, lines: [line(1, "a"), line(3, "c")] })
    const { added, active } = book.apply({ source: 2, lines: [line(2, "b")] })
    expect(texts(book)).toEqual(["a", "b", "c"])
    expect(added).toHaveLength(1)
    expect(active).toBe(true)
  })

  it("skips backlog lines it already holds", () => {
    const book = new LogBook(sources, {})
    book.apply({ source: 1, lines: [line(1, "a"), line(2, "b")] })
    book.apply({
      source: 1,
      backlog: true,
      lines: [line(1, "a"), line(0, "z")],
    })
    expect(texts(book)).toEqual(["z", "a", "b"])
  })

  it("ignores batches for sources it doesn't know", () => {
    const book = new LogBook(sources, {})
    expect(book.apply({ source: 9, lines: [line(1, "a")] })).toEqual({
      added: [],
      active: false,
    })
  })

  it("writes a notice once per state, and clears it when lines come", () => {
    const book = new LogBook(sources, {})
    book.apply({ source: 1, off: true })
    book.apply({ source: 1, off: true })
    expect(book.lines.map((r) => r.notice)).toEqual(["off"])
    expect(book.unavailable()).toBe(false) // worker hasn't said
    book.apply({ source: 2, refused: "no grant" })
    expect(book.unavailable()).toBe(true)
    book.apply({ source: 1, lines: [line(1, "back")] })
    expect(book.unavailable()).toBe(false)
  })

  it("puts drops before and ends after their batch's lines", () => {
    const book = new LogBook(sources, {})
    book.apply({ source: 1, dropped: 3, ended: true, lines: [line(5, "x")] })
    expect(book.lines.map((r) => r.notice ?? "line")).toEqual([
      "dropped",
      "line",
      "ended",
    ])
    expect(texts(book)[0]).toBe(
      "3 lines skipped: logged faster than the agent sends",
    )
  })

  it("trims to MAX_LINES, oldest first", () => {
    const book = new LogBook(sources.slice(0, 1), {})
    const lines = Array.from({ length: MAX_LINES + 10 }, (_, i) => ({
      t: new Date(Date.UTC(2026, 11, 1, 10, 0, 0, i)).toISOString(),
      s: "out",
      m: `line ${i}`,
    }))
    book.apply({ source: 1, lines })
    book.trim()
    expect(book.lines).toHaveLength(MAX_LINES)
    expect(texts(book)[0]).toBe("line 10")
  })

  it("clears its lines and what its sources said", () => {
    const book = new LogBook(sources, {})
    book.apply({ source: 1, off: true })
    book.clear()
    expect(book.lines).toEqual([])
    expect(book.sources.get(1)?.off).toBe(false)
  })
})

describe("matches", () => {
  const book = new LogBook(sources, {})
  book.apply({ source: 1, lines: [line(1, "GET /Health", "out")] })
  book.apply({ source: 2, lines: [line(2, "boom", "err")] })
  const [web, worker] = book.lines as [LogRecord, LogRecord]

  it("filters by source, stream and lower-cased text", () => {
    expect(matches(web, all)).toBe(true)
    expect(matches(web, { ...all, hidden: new Set([1]) })).toBe(false)
    expect(matches(worker, { ...all, stream: "out" })).toBe(false)
    expect(matches(web, { ...all, query: "health" })).toBe(true)
    expect(matches(web, { ...all, query: "post" })).toBe(false)
  })
})

describe("markRuns", () => {
  it("splits runs at the ranges, across run boundaries", () => {
    const runs = markRuns(
      [
        { text: "abc", classes: ["ansi-red"] },
        { text: "def", classes: [] },
      ],
      [[2, 4]],
    )
    expect(runs).toEqual([
      {
        classes: ["ansi-red"],
        parts: [
          { text: "ab", mark: false },
          { text: "c", mark: true },
        ],
      },
      {
        classes: [],
        parts: [
          { text: "d", mark: true },
          { text: "ef", mark: false },
        ],
      },
    ])
  })

  it("marks nothing for ranges past the text", () => {
    expect(markRuns([{ text: "ab", classes: [] }], [[5, 7]])).toEqual([
      { classes: [], parts: [{ text: "ab", mark: false }] },
    ])
  })
})
