"use client";

import Link from "next/link";
import { memo } from "react";
import type { Level } from "@/components/logs/levels";
import { Badge } from "@/components/page";
import type { Tone } from "@/components/ui/tone";
import { SpacerRow, useVirtualRows } from "@/components/ui/virtual";
import { cx } from "@/lib/cx";
import { clockMs, shortDate } from "@/lib/time";
import { type Line, rowKey } from "./use-runtime-lines";

const levelTone: Record<Level, Tone> = {
  debug: "mute",
  info: "mute",
  warn: "warn",
  error: "bad"
};
const messageTone: Record<Level, string> = {
  debug: "text-ink-muted",
  info: "text-ink",
  warn: "text-warn",
  error: "text-bad"
};

// A line's time in UTC, with its day when the span runs past one:
// "Dec 3 14:12:04.412".
export const when = (ms: number, long: boolean): string => {
  return long ? `${shortDate(ms)} ${clockMs(ms)}` : clockMs(ms);
};

const ROW = 37; // px a row takes before it is measured

// The runtime lines as a table, newest first, only the rows in view of
// scroller drawn. Its columns are fixed, so they hold their width whichever
// rows are drawn. empty is what it says with none.
export const RuntimeTable = ({
  lines,
  long,
  service,
  scroller,
  empty
}: {
  lines: readonly Line[];
  // The span runs past a day: times carry their day.
  long: boolean;
  service: { id: string; name: string };
  scroller: React.RefObject<HTMLElement | null>;
  empty: string;
}) => {
  const list = useVirtualRows({
    rows: lines,
    keyOf: rowKey,
    scroller,
    estimate: ROW,
    newest: "start"
  });
  return (
    <table className="w-full table-fixed border-collapse text-sm">
      <thead className="sticky top-0 z-10 bg-surface">
        <tr className="text-left text-xs font-medium text-ink-muted">
          <th
            scope="col"
            className={cx("py-2 ps-4 pe-3 font-medium", long ? "w-48" : "w-36")}
          >
            Timestamp (UTC)
          </th>
          <th scope="col" className="w-28 px-3 py-2 font-medium">
            Service
          </th>
          <th scope="col" className="py-2 ps-3 pe-4 font-medium">
            Message
          </th>
        </tr>
      </thead>
      <tbody>
        <SpacerRow ref={list.start} height={list.before} columns={3} />
        {list.items.map((item) => {
          const l = lines[item.index];
          if (!l) return null;
          return (
            <RuntimeRow
              key={item.key}
              index={item.index}
              measure={list.measure}
              line={l}
              long={long}
              serviceId={service.id}
              serviceName={service.name}
            />
          );
        })}
        <SpacerRow height={list.after} columns={3} />
        {lines.length === 0 && (
          <tr>
            <td colSpan={3} className="px-4 py-8 text-center text-ink-muted">
              {empty}
            </td>
          </tr>
        )}
      </tbody>
    </table>
  );
};

// One line. Memoized: a new batch draws only the rows it brings.
const RuntimeRow = memo(
  ({
    index,
    measure,
    line: l,
    long,
    serviceId,
    serviceName
  }: {
    // Its place in the lines, for the table to measure it by.
    index: number;
    measure: (el: HTMLElement | null) => void;
    line: Line;
    long: boolean;
    serviceId: string;
    serviceName: string;
  }) => {
    return (
      <tr
        ref={measure}
        data-index={index}
        className="border-t border-line align-baseline hover:bg-raised/50"
      >
        <td className="py-2 ps-4 pe-3 font-mono text-xs whitespace-nowrap text-ink-muted">
          <time dateTime={l.ts} data-tooltip={l.ts}>
            {when(l.ms, long)}
          </time>
        </td>
        <td className="truncate px-3 py-2">
          <Link href={`/services/${serviceId}`}>{serviceName}</Link>
        </td>
        <td className="py-2 ps-3 pe-4 font-mono text-xs">
          <span
            className={cx(
              "inline-flex items-baseline gap-2 wrap-anywhere",
              messageTone[l.level]
            )}
          >
            <Badge tone={levelTone[l.level]}>{l.level}</Badge>
            <span className="min-w-0">{l.message}</span>
          </span>
        </td>
      </tr>
    );
  }
);
