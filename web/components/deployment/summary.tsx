"use client";

import Link from "next/link";
import { Fragment } from "react";
import { Avatar } from "@/components/avatar";
import { StackBar } from "@/components/charts/stack-bar";
import { Icon } from "@/components/icon";
import {
  type Deployment,
  duration,
  seconds
} from "@/components/service/deployment";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";

type Service = components["schemas"]["ServiceDetail"];
type LogSource = components["schemas"]["LogSource"];

const two = (n: number) => String(n).padStart(2, "0");
const days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const months = [
  "Jan",
  "Feb",
  "Mar",
  "Apr",
  "May",
  "Jun",
  "Jul",
  "Aug",
  "Sep",
  "Oct",
  "Nov",
  "Dec"
];

// seconds of the day in UTC: "14:12:04".
const utcTime = (time: string): string => {
  const d = new Date(time);
  return `${two(d.getUTCHours())}:${two(d.getUTCMinutes())}:${two(d.getUTCSeconds())}`;
};

// The day and time in UTC: "Wed 3 Dec, 14:12:04".
const utcDay = (time: string): string => {
  const d = new Date(time);
  return `${days[d.getUTCDay()]} ${d.getUTCDate()} ${months[d.getUTCMonth()]}, ${utcTime(time)}`;
};

const via: Record<Deployment["kind"], string> = {
  push: "via GitHub push",
  manual: "by hand",
  rollback: "as a rollback",
  redeploy: "as a redeploy"
};

// How a deployment ended, after its finish time.
const ending: Record<Deployment["status"], string> = {
  queued: "",
  building: "",
  deploying: "",
  active: "live",
  removed: "live, since replaced",
  failed: "failed",
  cancelled: "cancelled"
};

const median = (values: number[]): number | null => {
  if (!values.length) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2
    ? (sorted[mid] ?? null)
    : ((sorted[mid - 1] ?? 0) + (sorted[mid] ?? 0)) / 2;
};

export const card = "rounded-tile border border-line bg-canvas";
export const cardHead =
  "flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-2.5 font-medium";

// What a deployment is: its commit, who asked for it, its image, where it
// runs, and its times.
export const FactsCard = ({
  d,
  service,
  deployments,
  containers
}: {
  d: Deployment;
  service: Service;
  deployments: Deployment[];
  // The containers it runs as, when it is the service's live deployment.
  containers: LogSource[];
}) => {
  const source = service.settings.source;
  const took = seconds(d.created_at, d.finished_at);
  const typical = median(
    deployments
      .filter((x) => x.status === "active" || x.status === "removed")
      .map((x) => seconds(x.created_at, x.finished_at))
      .filter((x): x is number => x != null)
  );
  const rows: [string, React.ReactNode][] = [];
  if (d.commit_sha) {
    const sha = d.commit_sha.slice(0, 7);
    rows.push([
      "Commit",
      source.kind === "repo" ? (
        <Fragment key="commit">
          <a
            href={`https://github.com/${source.repo}/commit/${d.commit_sha}`}
            className="font-mono"
            target="_blank"
            rel="noreferrer"
          >
            {sha}
          </a>{" "}
          on <span className="font-mono">{source.branch}</span> in{" "}
          <span className="font-mono">{source.repo}</span>
        </Fragment>
      ) : (
        <span key="commit" className="font-mono">
          {sha}
        </span>
      )
    ]);
  }
  if (d.commit_message) rows.push(["Message", d.commit_message]);
  rows.push([
    "Author",
    <span key="author" className="inline-flex items-center gap-1.5">
      <Avatar name={d.actor ?? "Meridian"} small />
      {d.actor ?? "Meridian"}, {via[d.kind]}
    </span>
  ]);
  if (source.kind === "repo") {
    rows.push([
      "Branch",
      <span key="branch" className="font-mono">
        {source.branch}
        {source.root_dir ? ` · root ${source.root_dir}` : ""}
        {source.dockerfile_path ? ` · ${source.dockerfile_path}` : ""}
      </span>
    ]);
  }
  if (d.image)
    rows.push([
      "Image",
      <span key="image" className="font-mono">
        {d.image}
      </span>
    ]);
  if (containers.length) {
    rows.push([
      containers.length > 1 ? "Containers" : "Server",
      <span key="where" className="flex flex-col gap-0.5">
        {containers.map((c) => {
          const name = c.title.endsWith(` on ${c.server}`)
            ? c.title.slice(0, -` on ${c.server}`.length)
            : c.title;
          return (
            <span key={c.id}>
              {c.server} · container{" "}
              <Link href={`/placements/${c.id}/logs`} className="font-mono">
                {name}
              </Link>
            </span>
          );
        })}
      </span>
    ]);
  }
  rows.push(["Made", utcDay(d.created_at)]);
  if (d.started_at) rows.push(["Started", utcTime(d.started_at)]);
  if (d.finished_at)
    rows.push([
      "Finished",
      `${utcTime(d.finished_at)}${ending[d.status] ? `, ${ending[d.status]}` : ""}`
    ]);
  if (took != null)
    rows.push([
      "Duration",
      <span key="took">
        <b className="font-semibold">{duration(took)}</b>
        {typical != null && (
          <span className="text-ink-muted">
            {" "}
            · median for {service.name} {duration(typical)}
          </span>
        )}
      </span>
    ]);

  return (
    <section className={card} aria-labelledby="h-facts">
      <div className={cardHead}>
        <span id="h-facts">Facts</span>
        <Link href="/events" className="text-xs font-normal">
          In activity
        </Link>
      </div>
      <dl className="grid grid-cols-facts gap-x-6 gap-y-2 p-4 text-sm terms:text-ink-muted defs:min-w-0 defs:wrap-anywhere">
        {rows.map(([term, value]) => (
          <Fragment key={term}>
            <dt>{term}</dt>
            <dd>{value}</dd>
          </Fragment>
        ))}
      </dl>
    </section>
  );
};

// The deployment's phases, from its times: queued until a builder took it,
// then built and started until it went live, failed or was cancelled. Only
// the phases it has a time for.
export const TimelineCard = ({ d }: { d: Deployment }) => {
  const queued = seconds(d.created_at, d.started_at);
  const rest = seconds(d.started_at, d.finished_at);
  const phases = [
    {
      name: "Queued",
      took:
        queued ??
        (d.started_at ? null : seconds(d.created_at, new Date().toISOString())),
      at: d.created_at,
      tone: "line" as const,
      bar: "bg-line-strong",
      done: d.started_at != null
    },
    ...(d.started_at
      ? [
          {
            name: "Build and start",
            took: rest ?? seconds(d.started_at, new Date().toISOString()),
            at: d.started_at,
            tone: "1" as const,
            bar: "bg-chart-1",
            done: d.finished_at != null
          }
        ]
      : [])
  ];
  const failed = d.status === "failed";
  return (
    <section className={card} aria-labelledby="h-timeline">
      <div className={cardHead}>
        <span id="h-timeline">Timeline</span>
        <span className="text-xs font-normal text-ink-muted">
          {utcTime(d.created_at)} →{" "}
          {d.finished_at ? utcTime(d.finished_at) : "now"}
        </span>
      </div>
      <div className="flex flex-col gap-4 p-4">
        <StackBar
          className="h-2.5"
          parts={phases.map((p) => ({
            label: p.name,
            value: p.took ?? 0,
            tone: p.tone
          }))}
          label={phases.map((p) => `${p.name} ${duration(p.took)}`).join(", ")}
        />
        <ol className="grid grid-cols-[repeat(auto-fit,minmax(min(96px,100%),1fr))] gap-2">
          {phases.map((p, i) => {
            const last = i === phases.length - 1;
            const bad = last && failed;
            return (
              <li
                key={p.name}
                className="flex flex-col overflow-hidden rounded-tile border border-line bg-surface"
              >
                <i className={cx("block h-0.75", p.bar)} />
                <div className="flex flex-col gap-0.5 px-2.5 py-2">
                  <span className="inline-flex items-center gap-1 text-xs text-ink icons:size-3.5">
                    {bad ? (
                      <Icon name="bad" className="text-bad" />
                    ) : p.done ? (
                      <Icon name="copied" className="text-ok" />
                    ) : (
                      <Icon
                        name="spinner"
                        className="text-info motion-safe:animate-spin"
                      />
                    )}
                    {p.name}
                  </span>
                  <span className="text-base/6 font-semibold">
                    {duration(p.took)}
                  </span>
                  <span className="font-mono text-xs text-ink-muted">
                    {utcTime(p.at)}
                  </span>
                </div>
              </li>
            );
          })}
        </ol>
        <Outcome d={d} />
      </div>
    </section>
  );
};

// How it ended, in a line.
const Outcome = ({ d }: { d: Deployment }) => {
  const live = d.status === "active" || d.status === "removed";
  if (live && d.finished_at) {
    return (
      <div className="flex items-start gap-2.5 rounded-tile border border-ok-line bg-ok-soft px-3.5 py-3 text-sm">
        <Icon name="copied" className="mt-0.5 size-4 shrink-0 text-ok" />
        <div className="flex flex-col gap-0.5">
          <span className="font-medium">Went live</span>
          <span className="text-xs">
            Live from {utcTime(d.finished_at)} UTC
            {d.status === "removed"
              ? " until a newer deployment replaced it."
              : "."}
          </span>
        </div>
      </div>
    );
  }
  if (d.status === "failed") {
    return (
      <div
        className="flex items-start gap-2.5 rounded-tile border border-bad-line bg-bad-soft px-3.5 py-3 text-sm"
        role="alert"
      >
        <Icon name="bad" className="mt-0.5 size-4 shrink-0 text-bad" />
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="font-medium">It failed</span>
          {d.error && <span className="text-xs wrap-anywhere">{d.error}</span>}
        </div>
      </div>
    );
  }
  if (d.status === "cancelled") {
    return (
      <p className="text-xs text-ink-muted">
        Cancelled{d.finished_at ? ` at ${utcTime(d.finished_at)} UTC` : ""}.
      </p>
    );
  }
  return (
    <p className="text-xs text-ink-muted">
      {d.status === "queued"
        ? "Waiting for a builder."
        : d.status === "building"
          ? "Building now."
          : "Starting its containers."}
    </p>
  );
};
