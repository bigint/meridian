"use client";

import Link from "next/link";
import { Fragment } from "react";
import { Avatar } from "@/components/avatar";
import { StackBar } from "@/components/charts/stack-bar";
import { Icon } from "@/components/icon";
import { type Deployment, seconds } from "@/components/service/deployment";
import { Alert } from "@/components/ui/alert";
import { CardHeader } from "@/components/ui/card";
import { NoValue } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { clockSeconds, duration, SHORT_WEEKDAYS, shortDate } from "@/lib/time";

type Service = components["schemas"]["ServiceDetail"];
type LogSource = components["schemas"]["LogSource"];

// The day and time in UTC: "Wed Dec 3, 14:12:04 UTC".
const utcDay = (time: string): string => {
  return `${SHORT_WEEKDAYS[new Date(time).getUTCDay()]} ${shortDate(time)}, ${clockSeconds(time)} UTC`;
};

// A span of seconds, or a dash when it isn't known.
const Took = ({ s }: { s: number | null }) => {
  return s == null ? <NoValue label="Unknown" /> : duration(s);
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

export const card = "rounded-card border border-line bg-canvas";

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
  if (d.started_at) rows.push(["Started", `${clockSeconds(d.started_at)} UTC`]);
  if (d.finished_at)
    rows.push([
      "Finished",
      `${clockSeconds(d.finished_at)} UTC${ending[d.status] ? `, ${ending[d.status]}` : ""}`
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
      <CardHeader title="Facts" id="h-facts">
        <Link href="/events" className="text-xs font-normal">
          In activity
        </Link>
      </CardHeader>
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
      <CardHeader title="Timeline" id="h-timeline">
        <span className="text-xs font-normal text-ink-muted">
          {clockSeconds(d.created_at)} →{" "}
          {d.finished_at ? clockSeconds(d.finished_at) : "now"} UTC
        </span>
      </CardHeader>
      <div className="flex flex-col gap-4 p-4">
        <StackBar
          className="h-2.5"
          parts={phases.map((p) => ({
            label: p.name,
            value: p.took ?? 0,
            tone: p.tone
          }))}
          label={phases
            .map(
              (p) =>
                `${p.name} ${p.took == null ? "unknown" : duration(p.took)}`
            )
            .join(", ")}
        />
        <ol className="grid grid-cols-[repeat(auto-fit,minmax(min(96px,100%),1fr))] gap-2">
          {phases.map((p, i) => {
            const last = i === phases.length - 1;
            const bad = last && failed;
            return (
              <li
                key={p.name}
                className="flex flex-col overflow-hidden rounded-card border border-line bg-surface"
              >
                <i className={cx("block h-0.75", p.bar)} />
                <div className="flex flex-col gap-0.5 px-2.5 py-2">
                  <span className="inline-flex items-center gap-1 text-xs text-ink icons:size-3.5">
                    {bad ? (
                      <Icon name="bad" className="text-bad" />
                    ) : p.done ? (
                      <Icon name="check" className="text-ok" />
                    ) : (
                      <Icon
                        name="spinner"
                        className="text-info motion-safe:animate-spin"
                      />
                    )}
                    <span className="sr-only">
                      {bad ? "Failed: " : p.done ? "Done: " : "In progress: "}
                    </span>
                    {p.name}
                  </span>
                  <span className="text-base/6 font-semibold">
                    <Took s={p.took} />
                  </span>
                  <span className="font-mono text-xs text-ink-muted">
                    {clockSeconds(p.at)}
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
      <Alert tone="ok" title="Went live" live={false}>
        <span className="text-xs">
          Live from {clockSeconds(d.finished_at)} UTC
          {d.status === "removed"
            ? " until a newer deployment replaced it."
            : "."}
        </span>
      </Alert>
    );
  }
  if (d.status === "failed") {
    return (
      <Alert tone="bad" title="It failed">
        {d.error && <span className="text-xs wrap-anywhere">{d.error}</span>}
      </Alert>
    );
  }
  if (d.status === "cancelled") {
    return (
      <p className="text-xs text-ink-muted">
        Cancelled{d.finished_at ? ` at ${clockSeconds(d.finished_at)} UTC` : ""}
        .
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
