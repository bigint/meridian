import Link from "next/link";
import { AlertBox, TimeAgo } from "@/components/page";
import { pluralize } from "@/lib/text";
import type { ServerSummary } from "./fleet";
import { compareVersions, newest } from "./versions";

// What to do about the agents that stopped reporting: who they are, when
// each last spoke, and which version it ran.
export const SilentAlert = ({
  silent,
  versions
}: {
  silent: ServerSummary[];
  versions: (string | null)[];
}) => {
  if (silent.length === 0) return null;
  const latest = newest(versions);
  return (
    <AlertBox
      tone="warn"
      title={
        silent.length === 1 && silent[0]
          ? `${silent[0]?.name} has stopped reporting`
          : `${pluralize(silent.length, "agent")} have stopped reporting`
      }
    >
      <ul className="flex flex-col gap-1">
        {silent.map((server) => (
          <li key={server.id} className="text-ink-muted">
            <Link href={`/servers/${server.id}`} className="font-mono text-xs">
              {server.name}
            </Link>
            : last report <TimeAgo time={server.last_seen_at} />
            {server.agent_version && <>, from agent {server.agent_version}</>}
            {latest &&
              server.agent_version &&
              compareVersions(server.agent_version, latest) < 0 && (
                <>; the newest agent is {latest}</>
              )}
          </li>
        ))}
      </ul>
      <p className="text-ink-muted">
        Containers on a silent server show as stale, and the next deploy skips
        it. Check the agent on the server. If the server is gone for good,
        remove it so its containers stop counting as stale.
      </p>
    </AlertBox>
  );
};
