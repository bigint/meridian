"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { AutoRefresh } from "@/components/auto-refresh";
import { CodeBlock } from "@/components/code-block";
import { ConfirmButton } from "@/components/confirm-button";
import {
  Badge,
  PageHeader,
  SectionHeader,
  SectionTitle,
  TimeAgo,
  TitledSection
} from "@/components/page";
import { Pending } from "@/components/pending";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Split, SplitAside, SplitMain } from "@/components/ui/split";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { pluralize } from "@/lib/text";
import { revokeToken } from "./changes";
import { TokenForm } from "./token-form";

export function AgentsView() {
  const read = useQuery(queries.agentTokens());
  const revoke = useAction({
    run: (id: number) => revokeToken(id),
    done: () => ({
      notice: "Revoked. Agents using it are refused from now on."
    }),
    alert: true
  });
  if (!read.data) return <Pending queries={[read]} />;
  const list = read.data;
  const { tokens, silent, never } = list;
  return (
    <>
      <AutoRefresh />
      <PageHeader
        title="Agents"
        meta="Each server runs an agent that reports its containers to Meridian. It needs a token to report, and revoking the token stops it."
      />

      <Split>
        <SplitMain as="section" aria-labelledby="section-install">
          <SectionHeader>
            <SectionTitle id="section-install">Install</SectionTitle>
          </SectionHeader>
          <p className="text-ink-muted">
            Add the agent to your infra repository as a Kaji config of its own,
            with two accessories. It only connects out to Meridian, and reads
            Docker through a proxy that allows nothing but reading containers:
            listing, inspecting, stats and logs.
          </p>
          <p className="text-ink-muted">
            Replace <code>SERVER</code> with every host that should report, and{" "}
            <code>REGION</code> and <code>PROVIDER</code> with your labels.
          </p>
          <CodeBlock code={list.install} label="config/meridian-agent.yml" />
        </SplitMain>

        <SplitAside as="div">
          <Card>
            <CardHeader>Connect a server</CardHeader>
            <CardBody>
              <ol className="list-decimal space-y-1 ps-5 text-ink-muted">
                <li>Create a token.</li>
                <li>
                  Export it as <code>MERIDIAN_TOKEN</code> where you run Kaji:
                  Kaji reads secrets from its environment.
                </li>
                <li>
                  Run{" "}
                  <code>
                    kaji accessory up docker -c config/meridian-agent.yml
                  </code>
                  , then <code>agent</code>. Kaji creates the{" "}
                  <code>meridian-agent</code> network the two share.
                </li>
              </ol>
              <TokenForm />
            </CardBody>
          </Card>
        </SplitAside>
      </Split>

      <TitledSection title="Tokens" count={tokens.length}>
        <TableWrap>
          <Table>
            <thead>
              <tr>
                <th scope="col">Label</th>
                <th scope="col">Server</th>
                <th scope="col">Last used</th>
                <th scope="col" className="text-end">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {tokens.map((token) => (
                <tr key={token.id}>
                  <th scope="row" className="whitespace-nowrap">
                    <span className="font-mono text-xs">{token.label}</span>
                    {token.fleet && (
                      <>
                        {" "}
                        <Badge>fleet</Badge>
                      </>
                    )}
                  </th>
                  <td className="whitespace-nowrap">
                    {token.server ? (
                      <Link
                        href={`/servers/${token.server.id}`}
                        className="font-mono text-xs"
                      >
                        {token.server.name}
                      </Link>
                    ) : (
                      <span className="text-ink-faint">
                        {token.fleet ? "many" : "binds on first contact"}
                      </span>
                    )}
                  </td>
                  <td className="whitespace-nowrap">
                    {token.revoked_at ? (
                      <Badge tone="bad">revoked</Badge>
                    ) : (
                      <TimeAgo time={token.last_used_at} />
                    )}
                  </td>
                  <td className="text-end">
                    {!token.revoked_at && (
                      <ConfirmButton
                        message={`Revoke “${token.label}”? Agents using it stop reporting.`}
                        variant="plain-danger"
                        size="small"
                        disabled={revoke.isPending}
                        onConfirm={() => revoke.mutate(token.id)}
                      >
                        Revoke
                      </ConfirmButton>
                    )}
                  </td>
                </tr>
              ))}
              {tokens.length === 0 && (
                <EmptyRow columns={4}>
                  No tokens yet. Create one to connect the first server.
                </EmptyRow>
              )}
            </tbody>
          </Table>
        </TableWrap>
      </TitledSection>

      <TitledSection title="Silent agents" count={silent.length}>
        <p className="text-xs text-ink-muted">
          Agents that haven&apos;t reported for three of their intervals, and at
          least 45 seconds.
        </p>
        <TableWrap>
          <Table>
            <thead>
              <tr>
                <th scope="col">Server</th>
                <th scope="col">Last seen</th>
                <th scope="col">Agent</th>
              </tr>
            </thead>
            <tbody>
              {silent.map((server) => (
                <tr key={server.id}>
                  <th scope="row">
                    <Link
                      href={`/servers/${server.id}`}
                      className="font-mono text-xs"
                    >
                      {server.name}
                    </Link>
                  </th>
                  <td>
                    <TimeAgo time={server.last_seen_at} />
                  </td>
                  <td className="font-mono text-xs">{server.agent_version}</td>
                </tr>
              ))}
              {silent.length === 0 && (
                <EmptyRow columns={3}>Every agent is reporting.</EmptyRow>
              )}
            </tbody>
          </Table>
        </TableWrap>
        {never.length > 0 && (
          <p className="text-xs text-ink-muted">
            No agent has ever reported from {pluralize(never.length, "server")}:{" "}
            {never.slice(0, 20).map((server, i) => (
              <span key={server.id}>
                {i > 0 && ", "}
                <Link href={`/servers/${server.id}`}>{server.name}</Link>
              </span>
            ))}
            {never.length > 20 && "…"}
          </p>
        )}
      </TitledSection>
    </>
  );
}
