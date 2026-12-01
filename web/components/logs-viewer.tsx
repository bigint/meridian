"use client"

import { useEffect, useRef } from "react"
import type { components } from "@/lib/api/schema"
import { LogsViewer as Viewer } from "@/lib/logs/viewer"

type LogView = components["schemas"]["LogView"]

type Handle = {
  disconnect(): void
  filter(): void
  pick(event: { currentTarget: HTMLElement }): void
  toggleSource(event: { currentTarget: HTMLElement }): void
  toggleWrap(): void
  toggleFollow(): void
  jump(): void
  clear(): void
  scrolled(): void
  expand(event: { target: EventTarget | null }): void
}

// The last 200 lines of each container and the new ones as they come, from
// /live. Nothing is stored: leave the page and the lines are gone. streams
// false hides the stdout/stderr switch, as on the traffic pages.
export function LogsViewer({
  view,
  empty = "No lines yet. New output from the container appears here.",
  streams = true,
}: {
  view: LogView
  empty?: string
  streams?: boolean
}) {
  const root = useRef<HTMLDivElement>(null)
  const viewer = useRef<Handle | null>(null)

  useEffect(() => {
    if (!root.current) return
    const v = new Viewer(root.current, {
      live: { stream: view.stream, grant: view.grant },
      sources: view.sources,
      targets: view.targets,
      empty,
    }) as unknown as Handle
    viewer.current = v
    return () => {
      v.disconnect()
      viewer.current = null
    }
  }, [view, empty])

  const multi = view.sources.length > 1

  return (
    <div
      className="logs"
      ref={root}
      data-state="connecting"
      data-multi={multi ? "" : undefined}
      data-wrap=""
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
            data-logs-target="filter"
            onInput={() => viewer.current?.filter()}
          />
          {streams && (
            <div className="segmented" role="group" aria-label="Streams">
              {[
                ["Both", "both"],
                ["stdout", "out"],
                ["stderr", "err"],
              ].map(([label, stream]) => (
                <button
                  key={stream}
                  type="button"
                  aria-pressed={stream === "both"}
                  data-stream={stream}
                  data-logs-target="stream"
                  onClick={(e) =>
                    viewer.current?.pick({ currentTarget: e.currentTarget })
                  }
                >
                  {label}
                </button>
              ))}
            </div>
          )}
          <button
            type="button"
            className="btn btn--small"
            aria-pressed="true"
            data-logs-target="wrap"
            onClick={() => viewer.current?.toggleWrap()}
          >
            Wrap
          </button>
          <button
            type="button"
            className="btn btn--small"
            aria-pressed="true"
            data-logs-target="follow"
            onClick={() => viewer.current?.toggleFollow()}
          >
            Follow
          </button>
          <button
            type="button"
            className="btn btn--small"
            onClick={() => viewer.current?.clear()}
          >
            Clear
          </button>
        </div>
        <span className="live__status" role="status">
          <span className="live__dot" aria-hidden="true"></span>
          <span data-logs-target="status">Connecting…</span>
        </span>
      </div>

      {multi && (
        <div className="logs__sources" role="group" aria-label="Containers">
          {view.sources.map((source) => (
            <button
              key={source.id}
              type="button"
              className="logs__chip"
              aria-pressed="true"
              data-tooltip={source.title}
              data-tone={source.tone}
              data-source-id={source.id}
              onClick={(e) =>
                viewer.current?.toggleSource({ currentTarget: e.currentTarget })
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
        data-logs-target="scroller"
        onScroll={() => viewer.current?.scrolled()}
      >
        <div
          className="logs__lines"
          data-logs-target="lines"
          onClick={(e) => viewer.current?.expand({ target: e.target })}
        ></div>
        <p className="logs__empty" data-logs-target="empty">
          {empty}
        </p>
      </div>

      <button
        type="button"
        className="btn btn--small btn--primary logs__jump"
        hidden
        data-logs-target="jump"
        onClick={() => viewer.current?.jump()}
      ></button>
    </div>
  )
}
