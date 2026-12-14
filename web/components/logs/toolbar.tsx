import { useEffect, useState } from "react";
import { Icon } from "@/components/icon";
import { chipClass } from "@/components/ui/chip";
import { LiveNote, type LiveTone } from "@/components/ui/live-note";
import { Segmented, segment } from "@/components/ui/segmented";
import { formatNumber } from "@/lib/text";
import type { Filter } from "./model";
import { ExplorerLink } from "./parts";
import { PAGE } from "./use-stored-tail";

const WAITING_AFTER = 10_000;

const STREAMS: [string, Filter["stream"]][] = [
  ["Both", "both"],
  ["stdout", "out"],
  ["stderr", "err"]
];

const LEVELS: [string, Filter["level"]][] = [
  ["All", "all"],
  ["Errors", "error"],
  ["Warnings", "warn"]
];

type State = "rejected" | "connecting" | "live" | "waiting" | "unavailable";

const STATUS: Record<Exclude<State, "live">, string> = {
  rejected: "Stopped: reload the page to keep reading",
  connecting: "Connecting…",
  waiting: "Waiting for new lines",
  unavailable: "Not streaming"
};

const TONE: Record<Exclude<State, "live">, LiveTone> = {
  rejected: "stopped",
  connecting: "quiet",
  waiting: "quiet",
  unavailable: "stopped"
};

// Ticks on its own so "live" turns "waiting" without redrawing the lines.
const LiveStatus = ({
  status,
  unavailable,
  heard
}: {
  status: string;
  unavailable: boolean;
  heard: number;
}) => {
  const [now, setNow] = useState<number | null>(null);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  const state: State =
    status === "rejected"
      ? "rejected"
      : status !== "connected"
        ? "connecting"
        : unavailable
          ? "unavailable"
          : now != null && now - heard > WAITING_AFTER
            ? "waiting"
            : "live";
  if (state === "live") return null;
  return <LiveNote tone={TONE[state]}>{STATUS[state]}</LiveNote>;
};

export const Toolbar = ({
  query,
  onQuery,
  level,
  onLevel,
  counts,
  stream,
  onStream,
  history,
  explorer,
  wrap,
  onWrap,
  follow,
  onFollow,
  live
}: {
  query: string;
  onQuery: (query: string) => void;
  level: Filter["level"];
  onLevel: (level: Filter["level"]) => void;
  counts: Record<Filter["level"], number>;
  stream: Filter["stream"];
  onStream: (stream: Filter["stream"]) => void;
  history: { keeps: boolean } | null;
  explorer?: string;
  wrap: boolean;
  onWrap: () => void;
  follow: boolean;
  onFollow: () => void;
  live: { status: string; unavailable: boolean; heard: number };
}) => {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <div className="relative max-w-75 min-w-44 flex-[1_1_220px]">
        <Icon
          name="search"
          className="pointer-events-none absolute start-2.5 top-1.75 size-3.5 text-ink-subtle"
        />
        <input
          type="search"
          name="log_filter"
          placeholder="Filter lines"
          autoComplete="off"
          className="h-7 w-full ps-8 font-mono text-xs"
          aria-label="Filter lines"
          value={query}
          onChange={(e) => onQuery(e.target.value)}
        />
      </div>
      {/* biome-ignore lint/a11y/useSemanticElements: a group of toggle buttons outside any form, so not a fieldset */}
      <div className="inline-flex gap-1.5" role="group" aria-label="Level">
        {LEVELS.map(([label, value]) => (
          <button
            key={value}
            type="button"
            className={chipClass(true)}
            aria-pressed={level === value}
            onClick={() => onLevel(value)}
          >
            {label}{" "}
            <b className="font-semibold text-ink">
              {formatNumber(counts[value])}
            </b>
          </button>
        ))}
      </div>
      <Segmented role="group" aria-label="Stream">
        {STREAMS.map(([label, value]) => (
          <button
            key={value}
            type="button"
            className={segment}
            aria-pressed={stream === value}
            onClick={() => onStream(value)}
          >
            {label}
          </button>
        ))}
      </Segmented>
      {history && (
        <span
          className={chipClass()}
          data-tooltip={
            history.keeps
              ? `The newest ${PAGE} stored lines, then lines as they arrive`
              : "Lines as they arrive; nothing is stored"
          }
          // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the tooltip
          tabIndex={0}
        >
          <Icon name="activity" />
          {history.keeps ? "Stored history, then live" : "Live only"}
        </span>
      )}
      <span className="ms-auto inline-flex flex-wrap items-center gap-1.5">
        {explorer && history?.keeps && <ExplorerLink href={explorer} />}
        <button
          type="button"
          className={chipClass(true)}
          aria-pressed={wrap}
          onClick={onWrap}
        >
          Wrap
        </button>
        <button
          type="button"
          className={chipClass(true)}
          aria-pressed={follow}
          onClick={onFollow}
        >
          <Icon name="download" />
          Follow
        </button>
        <LiveStatus {...live} />
      </span>
    </div>
  );
};
