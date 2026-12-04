"use client";

import Link from "next/link";
import { memo } from "react";
import type { Level } from "@/components/logs/levels";
import { Badge } from "@/components/page";
import type { Tone } from "@/components/ui/tone";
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

// The runtime lines as a table, newest first. empty is what it says with
// none.
export const RuntimeTable = ({
  lines,
  long,
  service,
  empty
}: {
  lines: readonly Line[];
  // The span runs past a day: times carry their day.
  long: boolean;
  service: { id: number; name: string };
  empty: string;
}) => {
  return (
    <table className="w-full border-collapse text-sm">
      <thead className="sticky top-0 bg-surface">
        <tr className="text-left text-2xs font-medium tracking-wide text-ink-muted uppercase">
          <th scope="col" className="w-36 py-2 ps-4 pe-3 font-medium">
            Timestamp (UTC)
          </th>
          <th scope="col" className="w-24 px-3 py-2 font-medium">
            Service
          </th>
          <th scope="col" className="py-2 ps-3 pe-4 font-medium">
            Message
          </th>
        </tr>
      </thead>
      <tbody>
        {lines.map((l) => (
          <RuntimeRow
            key={rowKey(l)}
            line={l}
            long={long}
            serviceId={service.id}
            serviceName={service.name}
          />
        ))}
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
    line: l,
    long,
    serviceId,
    serviceName
  }: {
    line: Line;
    long: boolean;
    serviceId: number;
    serviceName: string;
  }) => {
    return (
      <tr className="border-t border-line align-baseline hover:bg-raised/50">
        <td className="py-2 ps-4 pe-3 font-mono text-xs whitespace-nowrap text-ink-muted">
          <time dateTime={l.ts} data-tooltip={l.ts}>
            {when(l.ms, long)}
          </time>
        </td>
        <td className="px-3 py-2">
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
