import { toneBg } from "@/components/charts/format";
import { Legend } from "@/components/charts/stack-bar";
import { useVars } from "@/components/charts/vars";
import { PinnedImage } from "@/components/deployment/image";
import { Link } from "@/components/link";
import { median, took } from "@/components/service/deployment";
import { CardHeader } from "@/components/ui/card";
import { LivePill } from "@/components/ui/live-pill";
import { StatusBadge } from "@/components/ui/status";
import { Truncate } from "@/components/ui/text";
import { cx } from "@/lib/cx";
import { type DeploymentState, deploymentLook, isBusy } from "@/lib/states";
import { duration } from "@/lib/time";
import { ago, ms, type RecentDeployment, span, tag, week } from "./figures";

// A deployment's status. One removed from its servers here was superseded
// by the next deploy, so it says so.
const Status = ({ status }: { status: DeploymentState }) => {
  return (
    <StatusBadge
      {...deploymentLook(status === "removed" ? "superseded" : status)}
    />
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
  const commit = [d.commit_sha?.slice(0, 7), d.commit_message]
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
          className="shrink-0 font-medium text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
        >
          {tag(d)}
        </Link>
        <span className="min-w-0 flex-1 text-xs text-ink-muted">
          {commit ? (
            <Truncate text={commit} mono />
          ) : (
            d.image && <PinnedImage image={d.image} />
          )}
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
    length != null ? duration(length) : null,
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
  // How long its service's live deployments took, in milliseconds.
  const typical = (serviceId: string) => {
    const s = median(
      recent
        .filter((d) => d.service_id === serviceId && d.status === "active")
        .map(took)
    );
    return s == null ? null : s * 1000;
  };
  const done = recent.filter((d) => !isBusy(d.status)).slice(0, 4);
  const w = week(recent, now);
  const live = running.filter((d) => d.status !== "queued").length;

  return (
    <section
      className="min-w-0 rounded-card border border-line bg-canvas"
      aria-labelledby="deploying-now"
    >
      <CardHeader
        id="deploying-now"
        title={
          <>
            Deploying now
            {live > 0 && <LivePill tone="live">{live} running</LivePill>}
          </>
        }
      >
        <Legend
          items={[
            { label: "Queued", tone: "line" },
            { label: "Build", tone: "1" },
            { label: "Start", tone: "3" },
            { label: "Healthy", tone: "ok" }
          ]}
        />
      </CardHeader>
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
      <div className="border-t border-line">
        <CardHeader title="Recent deploys" as="h3" />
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
            ` · median ${duration(w.median)} from push to healthy`}
        </div>
      )}
    </section>
  );
};
