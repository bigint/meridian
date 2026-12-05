import { Fragment } from "react";
import { dotClass } from "@/components/ui/status";
import { cx } from "@/lib/cx";
import {
  type AgentStatus,
  agentLook,
  type ServerSummary,
  statusOf
} from "./fleet";
import { isBehind } from "./versions";

const words: Record<AgentStatus, string> = {
  reporting: "reporting",
  silent: "silent",
  never: "never reported"
};

// The line under the title: how many agents stand where, whether they all
// run Meridian's release, and how often they report.
export const Summary = ({
  servers,
  release
}: {
  servers: ServerSummary[];
  // Meridian's release; null for a development build, which no agent is
  // behind.
  release: string | null;
}) => {
  if (servers.length === 0) {
    return <span>No agent has reported yet.</span>;
  }
  const count = (status: AgentStatus) =>
    servers.filter((s) => statusOf(s) === status).length;
  const versions = servers.flatMap((s) =>
    s.agent_version ? [s.agent_version] : []
  );
  const behind = versions.filter((v) => isBehind(v, release)).length;
  const onRelease = versions.filter((v) => v === release).length;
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
            <span
              className={dotClass(agentLook[status].tone)}
              aria-hidden="true"
            />
            {n} {words[status]}
          </span>
        )
      }
    ];
  });
  if (release && versions.length) {
    const on = <span className="font-mono">{release}</span>;
    parts.push({
      key: "version",
      node: behind ? (
        <span className="text-warn">
          {behind} behind {on}
        </span>
      ) : onRelease === versions.length ? (
        <span>all on {on}</span>
      ) : (
        <span>
          {onRelease} of {versions.length} on {on}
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
    <>
      {parts.map((part) => (
        <Fragment key={part.key}>{part.node}</Fragment>
      ))}
    </>
  );
};
