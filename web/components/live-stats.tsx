"use client"

import { createContext, useContext, useEffect, useRef, useState } from "react"
import { Icon, type IconName } from "@/components/icon"
import {
  container,
  HINT_AFTER,
  level,
  status,
  STATUS,
  tile,
  WINDOW,
  type Frame,
  type Host,
  type MetricName,
} from "@/lib/live-stats"
import { useLive } from "@/lib/use-live"
import { Section, SectionHeader, SectionTitle } from "@/components/page"
import { SplitMain } from "@/components/ui/split"

const TILES: [MetricName, string, IconName][] = [
  ["cpu", "CPU", "cpu"],
  ["memory", "Memory", "memory"],
  ["load", "Load", "load"],
  ["disk", "Disk", "disk"],
]

type Stream = {
  latest: Frame | null
  window: Host[] // the last WINDOW host frames, oldest first
  lastFrameAt: number | null
}

// The latest frame, for the container cells in LiveServer's children.
const Latest = createContext<Frame | null>(null)

// A server's host numbers, drawn from the frames its agent streams while this
// page is open, and the latest frame for the LiveContainer cells in children.
export function LiveServer({
  serverId,
  children,
}: {
  serverId: number
  children: React.ReactNode
}) {
  const [stream, setStream] = useState<Stream>({
    latest: null,
    window: [],
    lastFrameAt: null,
  })
  // Ticks each second so "live" turns "paused" when frames stop. Null until
  // mounted, so the server's render and the first client render agree.
  const [clock, setClock] = useState<{ start: number; now: number } | null>(
    null,
  )

  useLive({ stream: "stats", server_id: serverId }, (data) => {
    const frame = data as Frame
    setStream((s) => ({
      latest: frame,
      window: frame.host ? [...s.window, frame.host].slice(-WINDOW) : s.window,
      lastFrameAt: Date.now(),
    }))
  })

  useEffect(() => {
    const start = Date.now()
    const tick = () => setClock({ start, now: Date.now() })
    tick()
    const timer = setInterval(tick, 1000)
    return () => clearInterval(timer)
  }, [])

  // A new server starts over.
  const [shown, setShown] = useState(serverId)
  if (shown !== serverId) {
    setShown(serverId)
    setStream({ latest: null, window: [], lastFrameAt: null })
  }

  const { latest, window, lastFrameAt } = stream
  const state = clock ? status(lastFrameAt, clock.now) : "connecting"
  const waiting =
    clock != null && lastFrameAt == null && clock.now - clock.start > HINT_AFTER

  return (
    <SplitMain>
      <div className="live" data-state={state}>
        <Section aria-labelledby="section-host-live">
          {/* The pill sits by the title, not at the far end: its words
              change with the state, and a right-aligned pill would jump as
              they do. */}
          <SectionHeader align="start">
            <SectionTitle id="section-host-live">Host</SectionTitle>
            <span className="live__status" role="status">
              <span className="live__dot" aria-hidden="true"></span>
              <span>{STATUS[state]}</span>
            </span>
          </SectionHeader>
          <div className="live__tiles">
            {TILES.map(([metric, label, icon]) => {
              const view = tile(metric, latest?.host, window)
              return (
                <div
                  key={metric}
                  className="live__tile"
                  role="group"
                  aria-label={
                    metric === "load" ? "Load, 1 minute average" : label
                  }
                  data-metric={metric}
                  data-level={view.level ?? undefined}
                >
                  <div className="live__label">
                    <span className="live__name">
                      <Icon name={icon} />
                      {label}
                      {metric === "load" && (
                        <>
                          {" "}
                          <span className="live__unit">1m</span>
                        </>
                      )}
                    </span>
                    <span className="live__capacity">{view.capacity}</span>
                  </div>
                  <div className="live__value" aria-live="off">
                    <span>{view.value}</span>
                    <span className="live__share">{view.share}</span>
                  </div>
                  <div className="live__range" aria-live="off">
                    {view.range}
                  </div>
                  <svg
                    className="live__spark"
                    viewBox="0 0 120 32"
                    preserveAspectRatio="none"
                    aria-hidden="true"
                  >
                    <line
                      className="live__floor"
                      x1="0"
                      y1="31.5"
                      x2="120"
                      y2="31.5"
                    />
                    <path className="live__area" d={view.area} />
                    <path className="live__trace" d={view.trace} />
                  </svg>
                </div>
              )
            })}
          </div>
          <p className="txt-small txt-muted" hidden={!(latest && !latest.host)}>
            Host numbers need the agent&apos;s /proc mount.
          </p>
          <p className="txt-small txt-muted" hidden={!waiting}>
            Nothing yet. The agent needs MERIDIAN_LIVE on, and a reachable
            /cable.
          </p>
        </Section>
      </div>
      <Latest value={latest}>{children}</Latest>
    </SplitMain>
  )
}

// A container row's CPU, memory and network cells, from LiveServer's latest
// frame. containerId is null for a container that isn't running.
export function LiveContainer({ containerId }: { containerId: string | null }) {
  const latest = useContext(Latest)
  const stats = containerId
    ? latest?.containers?.find((c) => c.id === containerId)
    : undefined
  const view = container(stats, latest?.host)

  return (
    <>
      <td className="stat" aria-live="off">
        <span className="stat__value" data-tooltip={view.cpuTooltip}>
          {view.cpu}
        </span>
        <Meter share={view.cpuShare} />
      </td>
      <td className="stat stat--memory" aria-live="off">
        <span className="stat__value" data-tooltip={view.memoryTooltip}>
          {view.memory}
        </span>
        <Meter share={view.memoryShare} />
      </td>
      <td className="stat stat--net" aria-live="off">
        <span className="stat__value">
          <span className="sr-only">In </span>
          <Icon name="download" size={12} />
          <span>{view.rx}</span>
        </span>
        <span className="stat__value">
          <span className="sr-only">Out </span>
          <Icon name="upload" size={12} />
          <span>{view.tx}</span>
        </span>
      </td>
    </>
  )
}

// The fill's width is a custom property set through the DOM: the CSP allows
// no style attribute, and a style prop would render one on the server.
function Meter({ share }: { share: number | null }) {
  const fill = useRef<HTMLSpanElement>(null)
  useEffect(() => {
    fill.current?.style.setProperty(
      "--share",
      share == null ? "0" : Math.min(share, 100).toFixed(1),
    )
  }, [share])
  return (
    <span className="meter" aria-hidden="true">
      <span
        ref={fill}
        className="meter__fill"
        data-level={level(share) ?? undefined}
      ></span>
    </span>
  )
}
