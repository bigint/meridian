"use client"

import {
  Fragment,
  memo,
  useCallback,
  useDeferredValue,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react"
import type { components } from "@/lib/api/schema"
import {
  LogBook,
  MAX_LINES,
  matches,
  type Batch,
  type Filter,
  type LogRecord,
} from "@/lib/logs/book"
import { markRuns, matchRanges } from "@/lib/logs/highlight"
import { clock } from "@/lib/logs/time"
import { useLive } from "@/lib/use-live"
import { Button } from "@/components/ui/button"
import { Segmented, segmentClass } from "@/components/ui/segmented"

type LogView = components["schemas"]["LogView"]

const WAITING_AFTER = 10_000 // ms without anything from the agents
const NEAR_BOTTOM = 4 // px from the end that still counts as the end

type State = "rejected" | "connecting" | "live" | "waiting" | "unavailable"

const STATUS: Record<State, string> = {
  rejected: "Stopped: reload the page to keep reading",
  connecting: "Connecting…",
  live: "Live",
  waiting: "Waiting for new lines",
  unavailable: "Not streaming",
}

const STREAMS: [string, Filter["stream"]][] = [
  ["Both", "both"],
  ["stdout", "out"],
  ["stderr", "err"],
]

const plural = (count: number, word: string) =>
  `${count.toLocaleString("en-US")} ${word}${count === 1 ? "" : "s"}`

// The last 200 lines of each container and the new ones as they come, from
// /live. Nothing is stored: leave the page and the lines are gone. streams
// false hides the stdout/stderr switch, as on the traffic pages.
export function LogsViewer(props: {
  view: LogView
  empty?: string
  streams?: boolean
}) {
  // A different stream or grant starts over with an empty book.
  return <Viewer key={`${props.view.stream}:${props.view.grant}`} {...props} />
}

function Viewer({
  view,
  empty = "No lines yet. New output from the container appears here.",
  streams = true,
}: {
  view: LogView
  empty?: string
  streams?: boolean
}) {
  const [book] = useState(() => new LogBook(view.sources, view.targets))
  // Bumped once a frame's batches are in the book, to draw them.
  const [, setVersion] = useState(0)
  const [query, setQuery] = useState("")
  const [stream, setStream] = useState<Filter["stream"]>("both")
  const [hidden, setHidden] = useState<ReadonlySet<number>>(new Set())
  const [wrap, setWrap] = useState(true)
  const [follow, setFollow] = useState(true)
  const [unseen, setUnseen] = useState(0)
  const [expanded, setExpanded] = useState<ReadonlySet<number>>(new Set())
  const [lastActivity, setLastActivity] = useState<number | null>(null)
  const [now, setNow] = useState<number | null>(null)

  // Typing in the filter stays quick; the rows catch up.
  const deferredQuery = useDeferredValue(query.toLowerCase())
  const filter: Filter = { query: deferredQuery, stream, hidden }

  const root = useRef<HTMLDivElement>(null)
  const scroller = useRef<HTMLDivElement>(null)
  // What the batch handler, outside render, needs of the latest render.
  const latest = useRef({ filter, follow, expanded })
  useEffect(() => {
    latest.current = { filter, follow, expanded }
  })

  // Batches wait for the next frame. A tab nobody looks at never gets one,
  // so once what waits is more than the page keeps, it is drawn at once.
  const queue = useRef<{
    batches: Batch[]
    lines: number
    frame: number | null
  }>({
    batches: [],
    lines: 0,
    frame: null,
  })
  const draw = useCallback(() => {
    const q = queue.current
    const batches = q.batches
    q.batches = []
    q.lines = 0
    q.frame = null

    let visible = 0
    let active = false
    for (const batch of batches) {
      const result = book.apply(batch)
      active ||= result.active
      for (const record of result.added)
        if (matches(record, latest.current.filter)) visible++
    }
    book.trim()

    if (active) setLastActivity(Date.now())
    if (!latest.current.follow && visible) setUnseen((n) => n + visible)
    setVersion((v) => v + 1)
  }, [book])

  // Connecting counts as hearing from the agents: the wait starts there.
  const [connectedAt, setConnectedAt] = useState<number | null>(null)
  const status = useLive(
    { stream: view.stream, grant: view.grant },
    (data) => {
      const batch = data as Batch
      if (!book.sources.has(batch.source)) return
      const q = queue.current
      q.batches.push(batch)
      q.lines += batch.lines?.length ?? 0
      if (q.lines > MAX_LINES) {
        if (q.frame != null) cancelAnimationFrame(q.frame)
        draw()
      } else {
        q.frame ??= requestAnimationFrame(draw)
      }
    },
    (changed) => {
      if (changed === "connected") setConnectedAt(Date.now())
    },
  )

  useEffect(
    () => () => {
      if (queue.current.frame != null) cancelAnimationFrame(queue.current.frame)
    },
    [],
  )

  // Ticks each second so "live" turns "waiting" when the agents go quiet.
  // Null until mounted, so the server's render and the first client render
  // agree.
  useEffect(() => {
    const tick = () => setNow(Date.now())
    const timer = setInterval(tick, 1000)
    return () => clearInterval(timer)
  }, [])

  // The source column is as wide as the longest label. Set through the DOM:
  // the CSP allows no style attribute.
  useEffect(() => {
    const longest = Math.max(...view.sources.map((s) => s.label.length))
    root.current?.style.setProperty(
      "--source-width",
      `calc(${longest}ch + 1.25rem)`,
    )
  }, [view.sources])

  const toBottom = useCallback(() => {
    const el = scroller.current
    if (el) el.scrollTop = el.scrollHeight
  }, [])

  // While following, every change to what's drawn ends at the newest line.
  useLayoutEffect(() => {
    if (follow) toBottom()
  })

  const changeFollow = (following: boolean) => {
    setFollow(following)
    if (following) setUnseen(0)
  }

  // Scrolling up lets go of the end; getting back to it picks it up again.
  const scrolled = () => {
    const el = scroller.current
    if (!el) return
    const atEnd = el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_BOTTOM
    if (atEnd !== follow) changeFollow(atEnd)
  }

  // A structured line opens to its whole object, and closes again. Reading
  // one line stops following, so it isn't scrolled away.
  const toggle = useCallback((id: number) => {
    const opening = !latest.current.expanded.has(id)
    if (opening && latest.current.follow) setFollow(false)
    setExpanded((open) => {
      const next = new Set(open)
      if (opening) next.add(id)
      else next.delete(id)
      return next
    })
  }, [])

  const clear = () => {
    book.clear()
    setExpanded(new Set())
    setUnseen(0)
    setVersion((v) => v + 1)
  }

  const multi = view.sources.length > 1
  const lines = book.lines
  let shown = 0
  const rows = lines.map((record) => {
    const visible = matches(record, filter)
    if (visible) shown++
    return (
      <Line
        key={record.id}
        record={record}
        visible={visible}
        query={visible ? deferredQuery : ""}
        multi={multi}
        expanded={expanded.has(record.id)}
        onToggle={toggle}
      />
    )
  })

  const heard = Math.max(lastActivity ?? 0, connectedAt ?? 0)
  const state: State =
    status === "rejected"
      ? "rejected"
      : status !== "connected"
        ? "connecting"
        : book.unavailable()
          ? "unavailable"
          : now != null && now - heard > WAITING_AFTER
            ? "waiting"
            : "live"

  return (
    <div
      className="logs"
      ref={root}
      data-wide=""
      data-state={state === "rejected" ? "unavailable" : state}
      data-multi={multi ? "" : undefined}
      data-wrap={wrap ? "" : undefined}
    >
      <div className="logs__bar">
        <div className="logs__tools">
          <input
            type="search"
            name="log_filter"
            placeholder="Filter lines"
            autoComplete="off"
            className="logs__filter"
            aria-label="Filter lines"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          {streams && (
            <Segmented role="group" aria-label="Streams">
              {STREAMS.map(([label, value]) => (
                <button
                  key={value}
                  type="button"
                  className={segmentClass()}
                  aria-pressed={stream === value}
                  onClick={() => setStream(value)}
                >
                  {label}
                </button>
              ))}
            </Segmented>
          )}
          <Button
            type="button"
            size="small"
            aria-pressed={wrap}
            className="aria-pressed:border-accent/40 aria-pressed:bg-accent-soft aria-pressed:text-accent-strong"
            onClick={() => setWrap((w) => !w)}
          >
            Wrap
          </Button>
          <Button
            type="button"
            size="small"
            aria-pressed={follow}
            className="aria-pressed:border-accent/40 aria-pressed:bg-accent-soft aria-pressed:text-accent-strong"
            onClick={() => changeFollow(!follow)}
          >
            Follow
          </Button>
          <Button type="button" size="small" onClick={clear}>
            Clear
          </Button>
        </div>
        <span className="live__status" role="status">
          <span className="live__dot" aria-hidden="true"></span>
          <span>{STATUS[state]}</span>
        </span>
      </div>

      {multi && (
        <div className="logs__sources" role="group" aria-label="Containers">
          {view.sources.map((source) => (
            <button
              key={source.id}
              type="button"
              className="logs__chip"
              aria-pressed={!hidden.has(source.id)}
              data-tooltip={source.title}
              data-tone={source.tone}
              onClick={() =>
                setHidden((off) => {
                  const next = new Set(off)
                  if (!next.delete(source.id)) next.add(source.id)
                  return next
                })
              }
            >
              {source.label}
            </button>
          ))}
        </div>
      )}

      <div
        className="logs__scroller"
        role="log"
        aria-label="Container logs"
        aria-live="off"
        tabIndex={0}
        ref={scroller}
        onScroll={scrolled}
      >
        <div className="logs__lines">{rows}</div>
        <p className="logs__empty" hidden={shown > 0}>
          {lines.length ? "No lines match." : empty}
        </p>
      </div>

      <Button
        type="button"
        variant="primary"
        size="small"
        className="logs__jump"
        hidden={follow || unseen === 0}
        onClick={() => changeFollow(true)}
      >
        {plural(unseen, "new line")}, jump to latest
      </Button>
    </div>
  )
}

// One row. Memoized: a new batch draws only the rows it adds, and typing in
// the filter redraws only the rows it shows or hides.
const Line = memo(function Line({
  record,
  visible,
  query,
  multi,
  expanded,
  onToggle,
}: {
  record: LogRecord
  visible: boolean
  query: string
  multi: boolean
  expanded: boolean
  onToggle: (id: number) => void
}) {
  const json = record.pretty != null
  return (
    <div
      className={json ? "logs__line logs__line--json" : "logs__line"}
      hidden={!visible}
      data-notice={record.notice}
      data-stream={record.stream}
      aria-expanded={json ? expanded : undefined}
      onClick={
        json
          ? (e) => {
              // Selecting text, or clicking in the open object, isn't a toggle.
              if ((e.target as Element).closest("[data-json]")) return
              if (window.getSelection()?.toString()) return
              onToggle(record.id)
            }
          : undefined
      }
    >
      <time className="logs__time" data-tooltip={record.title}>
        {clock(record.key)}
      </time>
      {multi && (
        <span
          className="logs__source"
          data-tone={record.source.tone}
          data-tooltip={record.source.title}
        >
          {record.source.label}
        </span>
      )}
      <span className="logs__text">
        <Text record={record} query={query} />
      </span>
      {json && expanded && (
        <pre className="logs__json" data-json="">
          {record.pretty}
        </pre>
      )}
    </div>
  )
})

// The message's runs, the filter's matches marked. Text only ever reaches the
// page as React text, never as markup.
function Text({ record, query }: { record: LogRecord; query: string }) {
  const ranges = query ? matchRanges(record.lower, query) : []
  const { segments } = record
  const only = segments.length === 1 ? segments[0] : undefined
  if (!ranges.length && only && !only.classes.length) return only.text
  return markRuns(segments, ranges).map((run, i) => {
    const parts = run.parts.map((part, j) =>
      part.mark ? <mark key={j}>{part.text}</mark> : part.text,
    )
    return run.classes.length ? (
      <span key={i} className={run.classes.join(" ")}>
        {parts}
      </span>
    ) : (
      <Fragment key={i}>{parts}</Fragment>
    )
  })
}
