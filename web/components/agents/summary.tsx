import { Fragment } from "react";
import { cx } from "@/lib/cx";
import { StatusDot } from "./agents-table";
import { type AgentStatus, type ServerSummary, statusOf } from "./fleet";
import { compareVersions, newest } from "./versions";

const words: Record<AgentStatus, string> = {
  reporting: "reporting",
  silent: "silent",
  never: "never reported"
};

// The line under the title: how many agents stand where, whether they all
// run the newest version, and how often they report.
export const Summary = ({ servers }: { servers: ServerSummary[] }) => {
  if (servers.length === 0) {
    return <p className="text-ink-muted">No agent has reported yet.</p>;
  }
  const count = (status: AgentStatus) =>
    servers.filter((s) => statusOf(s) === status).length;
  const latest = newest(servers.map((s) => s.agent_version));
  const behind = servers.filter(
    (s) =>
      latest && s.agent_version && compareVersions(s.agent_version, latest) < 0
  ).length;
  const intervals = servers.flatMap((s) =>
    s.interval_seconds ? [s.interval_seconds] : []
  );
  const low = Math.min(...intervals);
  const high = Math.max(...intervals);

  const parts: { key: string; node: React.ReactNode }[] = (
    ["reporting", "silent", "never"] as const
  ).flatMap((status) => {
    const n = count(status);
    if (n === 0 && status !== "reporting") return [];
    return [
      {
        key: status,
        node: (
          <span
            className={cx(
              "flex items-center gap-1.5",
              status === "silent" && "text-warn"
            )}
          >
            <StatusDot status={status} />
            {n} {words[status]}
          </span>
        )
      }
    ];
  });
  if (latest) {
    parts.push({
      key: "version",
      node: behind ? (
        <span className="text-warn">{behind} on an old version</span>
      ) : (
        <span>
          all on <span className="font-mono text-xs">{latest}</span>
        </span>
      )
    });
  }
  if (intervals.length) {
    parts.push({
      key: "interval",
      node: <span>every {low === high ? low : `${low}–${high}`} s</span>
    });
  }
  return (
    <p className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-ink-muted">
      {parts.map((part, i) => (
        <Fragment key={part.key}>
          {i > 0 && (
            <span className="text-ink-faint" aria-hidden="true">
              ·
            </span>
          )}
          {part.node}
        </Fragment>
      ))}
    </p>
  );
};
