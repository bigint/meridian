import { Fragment } from "react";
import { Icon, type IconName } from "@/components/icon";
import { Link } from "@/components/link";
import {
  type Deployment,
  liveAt,
  seconds,
  wentLive
} from "@/components/service/deployment";
import { Card, CardHeader } from "@/components/ui/card";
import { IconButton } from "@/components/ui/icon-button";
import type { LogSource, ServiceDetail } from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { pluralize } from "@/lib/text";
import {
  clockSeconds,
  duration,
  SHORT_WEEKDAYS,
  shortDate,
  timeAgoInWords
} from "@/lib/time";
import { useCopy } from "@/lib/use-copy";
import { shortId } from "@/lib/uuid";
import { PinnedImage } from "./image";

type Service = ServiceDetail;

const utcDay = (time: string): string => {
  return `${SHORT_WEEKDAYS[new Date(time).getUTCDay()]} ${shortDate(time)}, ${clockSeconds(time)} UTC`;
};

type StepState = "done" | "now" | "bad" | "off";

type Step = {
  name: string;
  took: number | null;
  when: string;
  state: StepState;
  bar: string;
};

const stepIcon: Record<StepState, { name: IconName; className: string }> = {
  done: { name: "check", className: "text-ok" },
  now: { name: "spinner", className: "text-info motion-safe:animate-spin" },
  bad: { name: "bad", className: "text-bad" },
  off: { name: "cancelled", className: "text-ink-muted" }
};

const stepWords: Record<StepState, string> = {
  done: "Done",
  now: "In progress",
  bad: "Failed",
  off: "Cancelled"
};

const lastState = (d: Deployment): StepState => {
  if (d.status === "failed") return "bad";
  if (d.status === "cancelled") return "off";
  return d.finished_at ? "done" : "now";
};

const lastBar: Record<StepState, string> = {
  done: "bg-ok",
  now: "bg-info",
  bad: "bg-bad",
  off: "bg-line-strong"
};

// A replaced one's finished_at is when it was replaced, so its own end is when it went live.
const endOf = (d: Deployment, deployments: Deployment[]): string | null => {
  return d.status === "removed" ? liveAt(d, deployments) : d.finished_at;
};

const stepsOf = (d: Deployment, deployments: Deployment[]): Step[] => {
  const now = new Date().toISOString();
  const end = endOf(d, deployments);
  const last = lastState(d);
  const steps: Step[] = [];
  if (d.started_at || !end) {
    steps.push({
      name: "Queued",
      took: seconds(d.created_at, d.started_at ?? now),
      when: `${clockSeconds(d.created_at)} UTC`,
      state: d.started_at ? "done" : last === "now" ? "now" : last,
      bar: "bg-line-strong"
    });
  }
  if (d.started_at) {
    steps.push({
      name: "Build and start",
      took: seconds(d.started_at, end ?? now),
      when: `${clockSeconds(d.started_at)} → ${end ? clockSeconds(end) : "now"}`,
      state: last,
      bar: lastBar[last]
    });
  } else if (end) {
    // Nothing to build: the image was already built.
    steps.push({
      name: "Start",
      took: seconds(d.created_at, end),
      when: `${clockSeconds(d.created_at)} → ${clockSeconds(end)}`,
      state: last,
      bar: lastBar[last]
    });
  }
  return steps;
};

const Outcome = ({
  d,
  deployments,
  activeId
}: {
  d: Deployment;
  deployments: Deployment[];
  activeId: string | null;
}) => {
  const from = liveAt(d, deployments);
  const other = activeId && activeId !== d.id ? `#${shortId(activeId)}` : null;
  let tone = "";
  let label = "Live";
  let big: string;
  let small: string;
  if (d.status === "active" && from) {
    tone = "bg-ok-soft text-ok";
    big = timeAgoInWords(new Date(from), new Date());
    small = `since ${clockSeconds(from)} UTC`;
  } else if (d.status === "removed" && from && d.finished_at) {
    label = "Was live";
    big = duration(seconds(from, d.finished_at) ?? 0);
    small = `until replaced at ${clockSeconds(d.finished_at)} UTC`;
  } else if (d.status === "failed" || d.status === "cancelled") {
    big = "Never";
    small = other ? `${other} kept serving` : "Nothing changed";
  } else {
    big = "Not yet";
    small = other ? `${other} keeps serving` : "Nothing serves yet";
  }
  return (
    <li className={cx("flex flex-col gap-0.5 px-4 py-3", tone)}>
      <span className="inline-flex items-center gap-1.5 text-xs font-medium">
        {tone && (
          <span className="size-1.5 rounded-full bg-ok" aria-hidden="true" />
        )}
        <span className={tone ? "" : "text-ink-muted"}>{label}</span>
      </span>
      <span
        className={cx(
          "text-base/6 font-semibold",
          !tone && label === "Live" && "font-medium text-ink-muted"
        )}
      >
        {big}
      </span>
      <span className={cx("text-xs", !tone && "text-ink-muted")}>{small}</span>
    </li>
  );
};

export const Progress = ({
  d,
  deployments,
  activeId,
  onShowBuild
}: {
  d: Deployment;
  deployments: Deployment[];
  activeId: string | null;
  onShowBuild: () => void;
}) => {
  const steps = stepsOf(d, deployments);
  const total = steps.reduce((sum, s) => sum + (s.took ?? 0), 0);
  return (
    <section
      aria-label="Progress"
      className="overflow-hidden rounded-card border border-line"
    >
      <ol className="grid divide-line max-sm:divide-y sm:auto-cols-fr sm:grid-flow-col sm:divide-x">
        {steps.map((s) => {
          const icon = stepIcon[s.state];
          return (
            <li key={s.name} className="flex flex-col gap-0.5 px-4 py-3">
              <span className="inline-flex items-center gap-1.5 text-xs text-ink-muted icons:size-3.5">
                <Icon name={icon.name} className={icon.className} />
                <span className="sr-only">{stepWords[s.state]}: </span>
                {s.name}
              </span>
              <span className="text-base/6 font-semibold">
                {s.took == null ? "—" : duration(s.took)}
              </span>
              <span className="font-mono text-xs text-ink-muted">{s.when}</span>
            </li>
          );
        })}
        <Outcome d={d} deployments={deployments} activeId={activeId} />
      </ol>
      <div className="flex h-1 bg-raised" aria-hidden="true">
        {total > 0 &&
          steps.map((s) => (
            <span
              key={s.name}
              className={s.bar}
              style={{ width: `${((s.took ?? 0) / total) * 100}%` }}
            />
          ))}
      </div>
      {d.status === "failed" && d.error && (
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-t border-bad-line bg-bad-soft px-4 py-2.5 text-bad">
          <span className="min-w-0 font-mono text-xs wrap-anywhere">
            {d.error}
          </span>
          <button
            type="button"
            className="cursor-pointer text-xs underline underline-offset-2"
            onClick={onShowBuild}
          >
            See build log
          </button>
        </div>
      )}
    </section>
  );
};

export const ServersCard = ({ containers }: { containers: LogSource[] }) => {
  return (
    <Card as="section" aria-labelledby="h-servers">
      <CardHeader
        title={`Running on ${pluralize(new Set(containers.map((c) => c.server)).size, "server")}`}
        id="h-servers"
      />
      <ul>
        {containers.map((c) => (
          <li
            key={c.id}
            className="grid grid-cols-[auto_minmax(0,8rem)_minmax(0,1fr)_auto] items-center gap-3 border-b border-line px-4 py-2.5 text-sm last:border-b-0"
          >
            <Icon name="check" className="size-3.5 text-ok" />
            <span className="truncate font-medium">{c.server}</span>
            <span className="truncate font-mono text-xs text-ink-muted">
              {c.name}
            </span>
            <Link
              href={`/placements/${c.id}/logs`}
              className="text-xs text-ink-muted"
            >
              Logs
            </Link>
          </li>
        ))}
      </ul>
    </Card>
  );
};

const CopyImage = ({ image }: { image: string }) => {
  const { copied, copy } = useCopy();
  return (
    <IconButton
      icon={copied ? "copied" : "copy"}
      label={copied ? "Copied" : "Copy image"}
      dense
      onClick={() => void copy(image)}
    />
  );
};

export const SourceCard = ({
  d,
  service,
  deployments
}: {
  d: Deployment;
  service: Service;
  deployments: Deployment[];
}) => {
  const source = service.settings.source;
  const repo = source.kind === "repo" ? source : null;
  const before = wentLive(d)
    ? deployments
        .filter((x) => x.id < d.id && wentLive(x))
        .reduce<Deployment | null>((a, x) => (a && a.id > x.id ? a : x), null)
    : null;
  const rows: [string, React.ReactNode][] = [];
  if (repo) {
    rows.push([
      "Repository",
      <a
        key="repo"
        href={`https://github.com/${repo.repo}`}
        className="font-mono"
        target="_blank"
        rel="noreferrer"
      >
        {repo.repo}
      </a>
    ]);
    rows.push([
      "Branch",
      <span key="branch" className="font-mono">
        {repo.branch}
        {repo.root_dir ? ` · root ${repo.root_dir}` : ""}
        {repo.dockerfile_path ? ` · ${repo.dockerfile_path}` : ""}
      </span>
    ]);
  }
  if (d.commit_sha) {
    const sha = d.commit_sha.slice(0, 7);
    rows.push([
      "Commit",
      repo ? (
        <a
          key="commit"
          href={`https://github.com/${repo.repo}/commit/${d.commit_sha}`}
          className="font-mono"
          target="_blank"
          rel="noreferrer"
        >
          {sha}
        </a>
      ) : (
        <span key="commit" className="font-mono">
          {sha}
        </span>
      )
    ]);
  }
  if (d.image)
    rows.push([
      "Image",
      <span key="image" className="-my-1 flex min-w-0 items-center gap-1">
        <PinnedImage image={d.image} className="text-xs" />
        <CopyImage image={d.image} />
      </span>
    ]);
  rows.push(["Made", utcDay(d.created_at)]);
  if (before)
    rows.push([
      "Replaces",
      <Link
        key="before"
        href={`/deployments/${before.id}`}
        className="font-mono"
      >
        #{shortId(before.id)}
      </Link>
    ]);

  return (
    <Card as="section" aria-labelledby="h-source">
      <CardHeader title="Source" id="h-source" />
      <dl className="grid grid-cols-facts gap-x-6 gap-y-2 p-4 text-sm terms:text-ink-muted defs:min-w-0 defs:wrap-anywhere">
        {rows.map(([term, value]) => (
          <Fragment key={term}>
            <dt>{term}</dt>
            <dd>{value}</dd>
          </Fragment>
        ))}
      </dl>
    </Card>
  );
};
