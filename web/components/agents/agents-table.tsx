"use client";

import Link from "next/link";
import { revokeToken } from "@/app/(shell)/agents/changes";
import { ConfirmButton } from "@/components/confirm-button";
import { Badge, TimeAgo } from "@/components/page";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { EmptyRow, Table } from "@/components/ui/table";
import { useAction } from "@/lib/api/action";
import { cx } from "@/lib/cx";
import { longDate } from "@/lib/time";
import {
  type AgentStatus,
  type ServerSummary,
  statusOf,
  type Token
} from "./fleet";
import { compareVersions, newest } from "./versions";

const dot: Record<AgentStatus, string> = {
  reporting: "bg-ok",
  silent: "bg-warn",
  never: "bg-ink-faint"
};
const said: Record<AgentStatus, string> = {
  reporting: "Reporting",
  silent: "Silent",
  never: "Never reported"
};

// A status as a coloured dot, its word for screen readers and the tooltip.
export const StatusDot = ({ status }: { status: AgentStatus }) => {
  return (
    <span
      className={cx("inline-block size-2 shrink-0 rounded-full", dot[status])}
      data-tooltip={said[status]}
    >
      <span className="sr-only">{said[status]}</span>
    </span>
  );
};

// Revoke one token, after asking.
const Revoke = ({ token }: { token: Token }) => {
  const revoke = useAction({
    run: (id: number) => revokeToken(id),
    done: () => ({
      notice: "Revoked. Agents using it are refused from now on."
    }),
    alert: true
  });
  return (
    <ConfirmButton
      message={`Revoke “${token.label}”? Agents using it stop reporting.`}
      variant="plain-danger"
      size="small"
      disabled={revoke.isPending}
      onConfirm={() => revoke.mutate(token.id)}
    >
      Revoke
    </ConfirmButton>
  );
};

// A server's tokens still in use, the most recently used first.
const activeTokensOf = (server: ServerSummary, tokens: Token[]) =>
  tokens
    .filter((t) => t.server?.id === server.id && !t.revoked_at)
    .sort((a, b) => (b.last_used_at ?? "").localeCompare(a.last_used_at ?? ""));

// Every agent on one line: whether it is heard, its version and interval,
// when it last reported, and the token it signs in with.
export const AgentsTable = ({
  servers,
  tokens
}: {
  servers: ServerSummary[];
  tokens: Token[];
}) => {
  const latest = newest(servers.map((s) => s.agent_version));
  const order: Record<AgentStatus, number> = {
    silent: 0,
    never: 1,
    reporting: 2
  };
  const sorted = [...servers].sort(
    (a, b) =>
      order[statusOf(a)] - order[statusOf(b)] || a.name.localeCompare(b.name)
  );
  return (
    <Card as="section" aria-label="Agents">
      <div className="overflow-x-auto">
        <Table>
          <thead>
            <tr>
              <th scope="col">Server</th>
              <th scope="col">Version</th>
              <th scope="col" className="text-end">
                Interval
              </th>
              <th scope="col">Last report</th>
              <th scope="col">Token</th>
              <th scope="col" className="text-end">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {sorted.map((server) => {
              const state = statusOf(server);
              const old =
                latest &&
                server.agent_version &&
                compareVersions(server.agent_version, latest) < 0;
              const active = activeTokensOf(server, tokens);
              const token = active[0];
              const revoked =
                !token && tokens.some((t) => t.server?.id === server.id);
              const about = [
                server.roles.join(" · "),
                server.labels.region
              ].filter(Boolean);
              return (
                <tr
                  key={server.id}
                  className={state === "silent" ? "bg-warn-soft" : undefined}
                >
                  <th scope="row" className="whitespace-nowrap">
                    <div className="flex items-center gap-2.5">
                      <StatusDot status={state} />
                      <div className="flex flex-col">
                        <Link
                          href={`/servers/${server.id}`}
                          className="font-mono text-xs"
                        >
                          {server.name}
                        </Link>
                        {about.length > 0 && (
                          <span className="text-xs font-normal text-ink-faint">
                            {about.join(" · ")}
                          </span>
                        )}
                      </div>
                    </div>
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
                    {server.interval_seconds ? (
                      `${server.interval_seconds} s`
                    ) : (
                      <span className="text-ink-faint">–</span>
                    )}
                  </td>
                  <td className="whitespace-nowrap">
                    {state === "never" ? (
                      <span className="text-ink-faint">
                        waiting for its first report
                      </span>
                    ) : state === "silent" ? (
                      <>
                        <span className="text-warn">
                          <TimeAgo time={server.last_seen_at} />
                        </span>
                        <span className="text-xs text-ink-faint">
                          {" "}
                          · silent
                        </span>
                      </>
                    ) : (
                      <TimeAgo time={server.last_seen_at} />
                    )}
                  </td>
                  <td className="whitespace-nowrap">
                    {token ? (
                      <>
                        <span className="font-mono text-xs text-ink">
                          {token.label}
                        </span>
                        {active.length > 1 && (
                          <span className="text-xs text-ink-faint">
                            {" "}
                            · {active.length - 1} more
                          </span>
                        )}
                      </>
                    ) : (
                      <span className="text-ink-faint">
                        {revoked ? "revoked" : "–"}
                      </span>
                    )}
                  </td>
                  <td className="text-end">
                    {token && <Revoke token={token} />}
                  </td>
                </tr>
              );
            })}
            {servers.length === 0 && (
              <EmptyRow columns={6}>
                No agent yet. Connect one and it shows up here.
              </EmptyRow>
            )}
          </tbody>
        </Table>
      </div>
      <CardFooter>
        An agent counts as silent after three of its intervals without a report,
        and at least 45 seconds. Containers on a silent server show as stale,
        and deploys skip it.
      </CardFooter>
    </Card>
  );
};

// The tokens no server is bound to: fleet tokens, which any new server joins
// with, and ones waiting for their first server. Nothing shows without one.
export const LooseTokens = ({ tokens }: { tokens: Token[] }) => {
  const loose = tokens.filter((t) => !t.server && !t.revoked_at);
  if (loose.length === 0) return null;
  return (
    <Card as="section" aria-label="Tokens without a server">
      <CardHeader>
        <span>Tokens without a server</span>
        <span className="text-xs font-normal text-ink-muted">
          A server is bound to its token the first time it reports.
        </span>
      </CardHeader>
      <div className="overflow-x-auto">
        <Table>
          <thead>
            <tr>
              <th scope="col">Label</th>
              <th scope="col">Joins</th>
              <th scope="col">Created</th>
              <th scope="col">Last used</th>
              <th scope="col" className="text-end">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {loose.map((token) => (
              <tr key={token.id}>
                <th scope="row" className="whitespace-nowrap">
                  <span className="font-mono text-xs">{token.label}</span>
                  {token.fleet && (
                    <>
                      {" "}
                      <Badge>Fleet</Badge>
                    </>
                  )}
                </th>
                <td className="whitespace-nowrap">
                  {token.fleet
                    ? "any new server"
                    : "the first server that uses it"}
                </td>
                <td className="whitespace-nowrap">
                  <time dateTime={token.created_at}>
                    {longDate(new Date(token.created_at))}
                  </time>
                </td>
                <td className="whitespace-nowrap">
                  <TimeAgo time={token.last_used_at} />
                </td>
                <td className="text-end">
                  <Revoke token={token} />
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      </div>
    </Card>
  );
};
