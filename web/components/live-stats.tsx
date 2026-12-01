"use client"

import { useEffect, useRef } from "react"
import { Icon, type IconName } from "@/components/icon"
import { LiveStats } from "@/lib/live-stats"

const TILES: [string, string, IconName][] = [
  ["cpu", "CPU", "cpu"],
  ["memory", "Memory", "memory"],
  ["load", "Load", "load"],
  ["disk", "Disk", "disk"],
]

// A server's host numbers, drawn from the frames its agent streams while this
// page is open, and the live cells of the containers table in children (rows
// marked data-live-container).
export function LiveServer({
  serverId,
  children,
}: {
  serverId: number
  children: React.ReactNode
}) {
  const root = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!root.current) return
    const stats = new LiveStats(root.current, serverId)
    return () => stats.disconnect()
  }, [serverId])

  return (
    <div className="split__main" ref={root}>
      <div
        className="live"
        data-state="connecting"
        data-live-stats-target="strip"
      >
        <section className="section" aria-labelledby="section-host-live">
          <div className="section__header">
            <h2 id="section-host-live" className="section__title">
              Host
            </h2>
            <span className="live__status" role="status">
              <span className="live__dot" aria-hidden="true"></span>
              <span data-live-stats-target="status">Connecting…</span>
            </span>
          </div>
          <div className="live__tiles">
            {TILES.map(([metric, label, icon]) => (
              <div
                key={metric}
                className="live__tile"
                role="group"
                aria-label={
                  metric === "load" ? "Load, 1 minute average" : label
                }
                data-metric={metric}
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
                  <span className="live__capacity" data-part="capacity"></span>
                </div>
                <div className="live__value" aria-live="off">
                  <span data-part="value">—</span>
                  <span className="live__share" data-part="share"></span>
                </div>
                <div className="live__range" aria-live="off" data-part="range">
                  avg — · peak —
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
                  <path className="live__area" data-part="area" d="" />
                  <path className="live__trace" data-part="trace" d="" />
                </svg>
              </div>
            ))}
          </div>
          <p
            className="txt-small txt-muted"
            data-live-stats-target="noHost"
            hidden
          >
            Host numbers need the agent&apos;s /proc mount.
          </p>
          <p
            className="txt-small txt-muted"
            data-live-stats-target="noFrames"
            hidden
          >
            Nothing yet. The agent needs MERIDIAN_LIVE on, and a reachable
            /cable.
          </p>
        </section>
      </div>
      {children}
    </div>
  )
}
