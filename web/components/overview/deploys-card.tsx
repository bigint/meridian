"use client";

import Link from "next/link";
import { toneBg } from "@/components/charts/format";
import { Legend } from "@/components/charts/stack-bar";
import { useVars } from "@/components/charts/vars";
import { Icon, type IconName } from "@/components/icon";
import { badgeClass } from "@/components/ui/badge";
import { LivePill } from "@/components/ui/live-pill";
import type { Tone } from "@/components/ui/tone";
import { cx } from "@/lib/cx";
import {
  ago,
  median,
  ms,
  type RecentDeployment,
  span,
  tag,
  took,
  week
} from "./figures";

const looks: Record<string, { tone: Tone; text: string; icon?: IconName }> = {
  queued: { tone: "mute", text: "Queued", icon: "stale" },
  building: { tone: "info", text: "Building", icon: "spinner" },
  deploying: { tone: "info", text: "Deploying", icon: "deploying" },
  active: { tone: "ok", text: "Active", icon: "in_sync" },
  failed: { tone: "bad", text: "Failed", icon: "missing" },
  cancelled: { tone: "mute", text: "Cancelled" },
  removed: { tone: "mute", text: "Superseded" }
};

const Status = ({ status }: { status: string }) => {
  const look = looks[status] ?? { tone: "mute" as Tone, text: status };
  return (
    <span className={badgeClass(look.tone)}>
      {look.icon && <Icon name={look.icon} />}
      {look.text}
    </span>
  );
};

// One stretch of a deployment's bar, as wide as its share of the whole.
type Part = { grow: number; className: string };

const Stretch = ({ grow, className }: Part) => {
  const ref = useVars<HTMLElement>({ "--grow": String(Math.max(grow, 0)) });
  return (
    <i
      ref={ref}
      className={cx("block h-full min-w-0.5 grow-(--grow) basis-0", className)}
    />
  );
};

const Phases = ({ parts, label }: { parts: Part[]; label: string }) => {
  return (
    <div
      className="flex h-2 gap-0.5 overflow-hidden rounded-full"
      role="img"
      aria-label={label}
    >
      {parts.map((p, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: a bar's stretches are in time order
        <Stretch key={i} {...p} />
      ))}
    </div>
  );
};

const queueTone = toneBg.line;

// The head of a deployment's row: its status, tag, commit and times.
const Line = ({
  d,
  meta,
  className,
  children
}: {
  d: RecentDeployment;
  meta: string;
  // The row's tint: the one under way is lit.
  className?: string;
  children?: React.ReactNode;
}) => {
  const commit = [d.commit_sha.slice(0, 7), d.commit_message]
    .filter(Boolean)
    .join(" ");
  return (
    <div
      className={cx(
        "flex flex-col gap-2 border-b border-line px-4 py-3 last:border-b-0",
        className
      )}
    >
      <div className="flex min-w-0 items-center gap-2.5">
        <Status status={d.status} />
        <Link
          href={`/deployments/${d.id}`}
          className="shrink-0 font-medium text-accent hover:underline"
        >
          {tag(d)}
        </Link>
        <span
          className="min-w-0 flex-1 truncate font-mono text-xs text-ink-muted"
          title={commit || d.image}
        >
          {commit || d.image}
        </span>
        <span className="shrink-0 text-xs text-ink-muted">{meta}</span>
      </div>
      {children}
    </div>
  );
};

// A deployment under way: queued for, then building or starting for so far,
// then roughly what is left, from how long its service's last deploys took.
const Running = ({
  d,
  typical,
  now
}: {
  d: RecentDeployment;
  typical: number | null;
  now: number;
}) => {
  const created = ms(d.created_at) ?? now;
  // An image deploy skips the build and the queue: it starts as it is made.
  const started = ms(d.started_at) ?? (d.status === "queued" ? null : created);
  const queued = (started ?? now) - created;
  const running = started == null ? 0 : now - started;
  const left = typical != null ? typical - (now - created) : null;
  const doing = d.status === "building" ? "build" : "start";
  const parts: Part[] = [
    { grow: queued / 1000, className: queueTone },
    ...(started != null
      ? [
          {
            grow: running / 1000,
            className: d.status === "building" ? toneBg["1"] : toneBg["3"]
          }
        ]
      : []),
    ...(left != null && left > 0
      ? [{ grow: left / 1000, className: "bg-raised" }]
      : [])
  ];
  const meta = [
    span(now - created),
    left != null && left > 0 ? `about ${span(left)} left` : null
  ]
    .filter(Boolean)
    .join(" · ");
  const label =
    started == null
      ? `Queued for ${span(queued)} so far`
      : `Queued ${span(queued)}, ${doing === "build" ? "building" : "starting"} for ${span(running)} so far`;
  return (
    <Line d={d} meta={meta} className="bg-accent-soft">
      <Phases parts={parts} label={label} />
    </Line>
  );
};

// A finished deployment: queued, then the rest to healthy (or to failing).
const Finished = ({ d, now }: { d: RecentDeployment; now: number }) => {
  const created = ms(d.created_at) ?? now;
  const started = ms(d.started_at);
  const ended = ms(d.finished_at);
  const length = took(d);
  const meta = [
    length != null ? span(length) : null,
    ago(ended ?? created, now)
  ]
    .filter(Boolean)
    .join(" · ");
  const known = length != null && started != null && ended != null;
  const outcome =
    d.status === "active"
      ? { tone: toneBg.ok, words: "healthy after" }
      : d.status === "failed"
        ? { tone: toneBg.bad, words: "failed after" }
        : { tone: toneBg.mute, words: "cancelled after" };
  return (
    <Line d={d} meta={meta}>
      {known && (
        <Phases
          parts={[
            { grow: (started - created) / 1000, className: queueTone },
            { grow: (ended - started) / 1000, className: outcome.tone }
          ]}
          label={`Queued ${span(started - created)}, ${outcome.words} ${span(ended - started)}`}
        />
      )}
    </Line>
  );
};

// What is deploying now, the last few deploys, and how the week went.
export const DeploysCard = ({
  running,
  recent
}: {
  running: RecentDeployment[];
  recent: RecentDeployment[];
}) => {
  const now = Date.now();
  const typical = (serviceId: number) =>
    median(
      recent
        .filter((d) => d.service_id === serviceId && d.status === "active")
        .map(took)
        .filter((t): t is number => t != null)
    );
  const done = recent
    .filter((d) => !["queued", "building", "deploying"].includes(d.status))
    .slice(0, 4);
  const w = week(recent, now);
  const live = running.filter((d) => d.status !== "queued").length;

  return (
    <section
      className="min-w-0 rounded-tile border border-line bg-canvas"
      aria-labelledby="deploying-now"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3 font-medium">
        <h2
          id="deploying-now"
          className="inline-flex items-center gap-2 text-sm font-medium"
        >
          Deploying now
          {live > 0 && <LivePill tone="live">{live} running</LivePill>}
        </h2>
        <Legend
          items={[
            { label: "Queued", tone: "line" },
            { label: "Build", tone: "1" },
            { label: "Start", tone: "3" },
            { label: "Healthy", tone: "ok" }
          ]}
        />
      </div>
      {running.length ? (
        <div>
          {running.map((d) => (
            <Running
              key={d.id}
              d={d}
              typical={typical(d.service_id)}
              now={now}
            />
          ))}
        </div>
      ) : (
        <p className="px-4 py-3 text-xs text-ink-muted">
          Nothing is deploying.
        </p>
      )}
      <div className="flex items-center justify-between gap-2 border-y border-line px-4 py-3 font-medium">
        <h3 className="text-sm font-medium">Recent deploys</h3>
        <Link href="/events" className="text-xs text-accent hover:underline">
          All activity
        </Link>
      </div>
      {done.length ? (
        <div>
          {done.map((d) => (
            <Finished key={d.id} d={d} now={now} />
          ))}
        </div>
      ) : (
        <p className="px-4 py-3 text-xs text-ink-muted">No deploys yet.</p>
      )}
      {w.finished > 0 && (
        <div className="border-t border-line px-4 py-2.5 text-xs text-ink-muted">
          {w.succeeded} of {w.finished} deploys this week succeeded
          {w.median != null &&
            ` · median ${span(w.median)} from push to healthy`}
        </div>
      )}
    </section>
  );
};
