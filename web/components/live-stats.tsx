"use client";

import { createContext, useContext, useEffect, useRef, useState } from "react";
import { Icon, type IconName } from "@/components/icon";
import { Section, SectionHeader, SectionTitle } from "@/components/page";
import { LivePill, type LiveTone } from "@/components/ui/live-pill";
import { SplitMain } from "@/components/ui/split";
import { cx } from "@/lib/cx";
import {
  container,
  type Frame,
  HINT_AFTER,
  type Host,
  level,
  type MetricName,
  STATUS,
  status,
  tile,
  WINDOW
} from "@/lib/live-stats";
import { useLive } from "@/lib/use-live";

const TILES: [MetricName, string, IconName][] = [
  ["cpu", "CPU", "cpu"],
  ["memory", "Memory", "memory"],
  ["load", "Load", "load"],
  ["disk", "Disk", "disk"]
];

const TONE: Record<ReturnType<typeof status>, LiveTone> = {
  connecting: "quiet",
  live: "live",
  paused: "stopped"
};

// A tile's number and sparkline take its level's colour.
const LEVEL: Record<string, string> = {
  none: "text-ink",
  warn: "text-warn",
  bad: "text-bad"
};
const SPARK: Record<string, string> = {
  none: "text-accent",
  warn: "text-warn",
  bad: "text-bad"
};

type Stream = {
  latest: Frame | null;
  window: Host[]; // the last WINDOW host frames, oldest first
  lastFrameAt: number | null;
};

// The latest frame, for the container cells in LiveServer's children.
const Latest = createContext<Frame | null>(null);

// A server's host numbers, drawn from the frames its agent streams while this
// page is open, and the latest frame for the LiveContainer cells in children.
export function LiveServer({
  serverId,
  children
}: {
  serverId: number;
  children: React.ReactNode;
}) {
  const [stream, setStream] = useState<Stream>({
    latest: null,
    window: [],
    lastFrameAt: null
  });
  // Ticks each second so "live" turns "paused" when frames stop. Null until
  // mounted, so the server's render and the first client render agree.
  const [clock, setClock] = useState<{ start: number; now: number } | null>(
    null
  );

  useLive({ stream: "stats", server_id: serverId }, (data) => {
    const frame = data as Frame;
    setStream((s) => ({
      latest: frame,
      window: frame.host ? [...s.window, frame.host].slice(-WINDOW) : s.window,
      lastFrameAt: Date.now()
    }));
  });

  useEffect(() => {
    const start = Date.now();
    const tick = () => setClock({ start, now: Date.now() });
    tick();
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  }, []);

  // A new server starts over.
  const [shown, setShown] = useState(serverId);
  if (shown !== serverId) {
    setShown(serverId);
    setStream({ latest: null, window: [], lastFrameAt: null });
  }

  const { latest, window, lastFrameAt } = stream;
  const state = clock ? status(lastFrameAt, clock.now) : "connecting";
  const waiting =
    clock != null &&
    lastFrameAt == null &&
    clock.now - clock.start > HINT_AFTER;

  // Without frames the numbers are the last ones, not the current ones:
  // data-live="paused" dims them (the live-paused variant), here and in the
  // container cells in children.
  return (
    <SplitMain data-live={state}>
      <Section aria-labelledby="section-host-live" className="@container">
        {/* The pill sits by the title, not at the far end: its words
            change with the state, and a right-aligned pill would jump as
            they do. */}
        <SectionHeader align="start">
          <SectionTitle id="section-host-live">Host</SectionTitle>
          <LivePill tone={TONE[state]}>{STATUS[state]}</LivePill>
        </SectionHeader>
        {/* Four across, or two by two: never three and a straggler. */}
        <div className="grid grid-cols-2 gap-3 @2xl:grid-cols-4">
          {TILES.map(([metric, label, icon]) => {
            const view = tile(metric, latest?.host, window);
            return (
              // biome-ignore lint/a11y/useSemanticElements: a tile of figures, not form controls, so not a fieldset
              <div
                key={metric}
                className="flex min-w-0 flex-col overflow-hidden rounded-lg border border-line bg-canvas pt-3"
                role="group"
                aria-label={
                  metric === "load" ? "Load, 1 minute average" : label
                }
                data-metric={metric}
              >
                <div className="flex items-center justify-between gap-2 px-3 text-xs">
                  <span className="inline-flex items-center gap-1.5 font-semibold text-accent icons:size-3.5">
                    <Icon name={icon} />
                    {label}
                    {metric === "load" && (
                      <>
                        {" "}
                        <span className="font-normal text-ink-faint">1m</span>
                      </>
                    )}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-end text-ink-faint">
                    {view.capacity}
                  </span>
                </div>
                <div
                  className={cx(
                    "mt-1 px-3 text-2xl/7 font-semibold tracking-tight whitespace-nowrap live-paused:opacity-50",
                    LEVEL[view.level ?? "none"]
                  )}
                  aria-live="off"
                >
                  <span>{view.value}</span>
                  <span className="text-xs font-normal tracking-normal text-ink-faint">
                    {view.share}
                  </span>
                </div>
                <div
                  className="truncate px-3 text-xs text-ink-faint"
                  aria-live="off"
                >
                  {view.range}
                </div>
                <svg
                  className={cx(
                    "mt-2 block h-9 w-full live-paused:opacity-50",
                    SPARK[view.level ?? "none"]
                  )}
                  viewBox="0 0 120 32"
                  preserveAspectRatio="none"
                  aria-hidden="true"
                >
                  <line
                    data-spark="floor"
                    x1="0"
                    y1="31.5"
                    x2="120"
                    y2="31.5"
                  />
                  <path data-spark="area" d={view.area} />
                  <path data-spark="trace" d={view.trace} />
                </svg>
              </div>
            );
          })}
        </div>
        <p
          className="text-xs text-ink-muted"
          hidden={!(latest && !latest.host)}
        >
          Host numbers need the agent&apos;s /proc mount.
        </p>
        <p className="text-xs text-ink-muted" hidden={!waiting}>
          Nothing yet. The agent needs MERIDIAN_LIVE on, and a reachable
          /agent/live.
        </p>
      </Section>
      <Latest value={latest}>{children}</Latest>
    </SplitMain>
  );
}

// A container row's CPU, memory and network cells, from LiveServer's latest
// frame. containerId is null for a container that isn't running.
export function LiveContainer({ containerId }: { containerId: string | null }) {
  const latest = useContext(Latest);
  const stats = containerId
    ? latest?.containers?.find((c) => c.id === containerId)
    : undefined;
  const view = container(stats, latest?.host);

  // Fixed widths (data-tight: the table's tighter padding) and tabular
  // numerals keep rows from shifting as the numbers change.
  return (
    <>
      <td
        className={cx(statCell, "w-19 min-w-19")}
        data-tight=""
        aria-live="off"
      >
        <span className={statValue} data-tooltip={view.cpuTooltip}>
          {view.cpu}
        </span>
        <Meter share={view.cpuShare} />
      </td>
      <td
        className={cx(statCell, "w-22 min-w-22")}
        data-tight=""
        aria-live="off"
      >
        <span className={statValue} data-tooltip={view.memoryTooltip}>
          {view.memory}
        </span>
        <Meter share={view.memoryShare} />
      </td>
      <td
        className={cx(statCell, "w-26 min-w-26")}
        data-tight=""
        aria-live="off"
      >
        <span className={statValue}>
          <span className="sr-only">In </span>
          <Icon name="download" size={12} />
          <span>{view.rx}</span>
        </span>
        <span className={statValue}>
          <span className="sr-only">Out </span>
          <Icon name="upload" size={12} />
          <span>{view.tx}</span>
        </span>
      </td>
    </>
  );
}

const statCell = "text-end whitespace-nowrap live-paused:opacity-50";
const statValue =
  "flex items-center justify-end gap-0.75 font-mono text-xs text-ink icons:text-ink-faint";

// The fill's width is a custom property set through the DOM: the CSP allows
// no style attribute, and a style prop would render one on the server.
function Meter({ share }: { share: number | null }) {
  const fill = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    fill.current?.style.setProperty(
      "--share",
      share == null ? "0%" : `${Math.min(share, 100).toFixed(1)}%`
    );
  }, [share]);
  return (
    <span
      className="mt-1 block h-1 overflow-hidden rounded-full bg-raised"
      aria-hidden="true"
    >
      <span
        ref={fill}
        className="block h-full w-(--share,0%) max-w-full rounded-full bg-accent data-[level=bad]:bg-bad data-[level=warn]:bg-warn motion-safe:transition-all motion-safe:duration-400 motion-safe:ease-out"
        data-level={level(share) ?? undefined}
      ></span>
    </span>
  );
}
