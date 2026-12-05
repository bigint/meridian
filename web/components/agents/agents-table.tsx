"use client";

import Link from "next/link";
import { revokeToken } from "@/app/(shell)/agents/changes";
import { ConfirmButton } from "@/components/confirm-button";
import { Badge, TimeAgo } from "@/components/page";
import { Card, CardHeader } from "@/components/ui/card";
import { StatusDot } from "@/components/ui/status";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { NoValue } from "@/components/ui/text";
import { useAction } from "@/lib/api/action";
import { longDate } from "@/lib/time";
import {
  type AgentStatus,
  agentLook,
  type ServerSummary,
  statusOf,
  type Token
} from "./fleet";
import { isBehind } from "./versions";

// Revoke one token, after asking.
const Revoke = ({ token }: { token: Token }) => {
  const revoke = useAction({
    run: (id: string) => revokeToken(id),
    done: () => ({
      notice: "Revoked. Agents using it are refused from now on."
    }),
    alert: true
  });
  return (
    <ConfirmButton
      message={`Revoke “${token.label}”?`}
      detail="Agents using it are refused from then on, so they stop reporting."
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

// Every agent on one line: whether it is heard, its version (flagged when
// behind Meridian's release) and interval, when it last reported, and the
// token it signs in with.
export const AgentsTable = ({
  servers,
  tokens,
  release
}: {
  servers: ServerSummary[];
  tokens: Token[];
  // Meridian's release; null for a development build.
  release: string | null;
}) => {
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
      <TableWrap flush>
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
              const old = isBehind(server.agent_version, release);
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
                      <StatusDot {...agentLook[state]} />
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
                      <NoValue />
                    )}
                  </td>
                  <td className="text-end whitespace-nowrap">
                    {server.interval_seconds ? (
                      `${server.interval_seconds} s`
                    ) : (
                      <NoValue />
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
                    ) : revoked ? (
                      <span className="text-ink-muted">revoked</span>
                    ) : (
                      <NoValue />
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
      </TableWrap>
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
      <CardHeader title="Tokens without a server">
        <span className="text-xs font-normal text-ink-muted">
          A server is bound to its token the first time it reports.
        </span>
      </CardHeader>
      <TableWrap flush>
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
      </TableWrap>
    </Card>
  );
};
