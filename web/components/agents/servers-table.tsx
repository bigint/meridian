import Link from "next/link";
import { Icon } from "@/components/icon";
import { Badge, TimeAgo } from "@/components/page";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { EmptyRow, Table } from "@/components/ui/table";
import { type AgentStatus, type ServerSummary, statusOf } from "./fleet";
import { compareVersions, newest } from "./versions";

const status: Record<
  AgentStatus,
  {
    tone: "ok" | "warn" | "mute";
    icon: "in_sync" | "stale" | "unknown";
    text: string;
  }
> = {
  reporting: { tone: "ok", icon: "in_sync", text: "Reporting" },
  silent: { tone: "warn", icon: "stale", text: "Silent" },
  never: { tone: "mute", icon: "unknown", text: "Never reported" }
};

// Each server's agent: its version, how often it reports, when it last did
// and whether it is heard.
export const AgentsByServer = ({ servers }: { servers: ServerSummary[] }) => {
  const latest = newest(servers.map((s) => s.agent_version));
  const never = servers.filter((s) => statusOf(s) === "never").length;
  return (
    <Card as="section" aria-label="Agents by server">
      <CardHeader>
        <span>Agents by server</span>
        <span className="text-xs font-normal text-ink-muted">
          {servers.length} {servers.length === 1 ? "server" : "servers"}
        </span>
      </CardHeader>
      <div className="overflow-x-auto">
        <Table>
          <thead>
            <tr>
              <th scope="col">Server</th>
              <th scope="col">Version</th>
              <th scope="col" className="text-end">
                Interval
              </th>
              <th scope="col">Last seen</th>
              <th scope="col">Status</th>
            </tr>
          </thead>
          <tbody>
            {servers.map((server) => {
              const state = statusOf(server);
              const s = status[state];
              const old =
                latest &&
                server.agent_version &&
                compareVersions(server.agent_version, latest) < 0;
              return (
                <tr
                  key={server.id}
                  className={state === "silent" ? "bg-warn-soft" : undefined}
                >
                  <th scope="row" className="whitespace-nowrap">
                    <Link
                      href={`/servers/${server.id}`}
                      className="font-mono text-xs"
                    >
                      {server.name}
                    </Link>
                    {server.labels.region && (
                      <span className="ms-2 text-xs font-normal text-ink-muted">
                        {server.labels.region}
                      </span>
                    )}
                  </th>
                  <td>
                    {server.agent_version ? (
                      <Badge mono tone={old ? "warn" : undefined}>
                        {server.agent_version}
                        {old && " · update"}
                      </Badge>
                    ) : (
                      <span className="text-ink-faint">–</span>
                    )}
                  </td>
                  <td className="text-end whitespace-nowrap">
                    {server.interval_seconds
                      ? `${server.interval_seconds} s`
                      : "–"}
                  </td>
                  <td className="whitespace-nowrap">
                    <TimeAgo time={server.last_seen_at} />
                  </td>
                  <td>
                    <Badge tone={s.tone}>
                      <Icon name={s.icon} />
                      {s.text}
                    </Badge>
                  </td>
                </tr>
              );
            })}
            {servers.length === 0 && (
              <EmptyRow columns={5}>
                No server yet. Install the agent to add the first.
              </EmptyRow>
            )}
          </tbody>
        </Table>
      </div>
      <CardFooter>
        {never > 0
          ? `${never} ${never === 1 ? "server has" : "servers have"} never reported. `
          : "Every server has reported at least once. "}
        An agent counts as silent after three of its intervals without a report,
        and at least 45 seconds.
      </CardFooter>
    </Card>
  );
};
