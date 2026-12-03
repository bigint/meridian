"use client";

import { useQuery } from "@tanstack/react-query";
import { statusOf } from "@/components/agents/fleet";
import { SilentBadge } from "@/components/agents/head";
import { AgentHealth } from "@/components/agents/health";
import { AgentsByServer } from "@/components/agents/servers-table";
import { SilentAlert } from "@/components/agents/silent-alert";
import { Tokens } from "@/components/agents/tokens";
import { AutoRefresh } from "@/components/auto-refresh";
import { CodeBlock } from "@/components/code-block";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { queries } from "@/lib/api/queries";

// Agents: whether each server's agent is heard, which version it runs, and
// the tokens they sign in with.
export const AgentsView = () => {
  useCrumbs([{ label: "Agents", href: "/agents" }]);
  const tokens = useQuery(queries.agentTokens());
  const servers = useQuery(queries.servers({}));
  if (!tokens.data || !servers.data) {
    return <Pending queries={[tokens, servers]} />;
  }
  const list = tokens.data;
  const all = servers.data.servers;
  const silent = all.filter((s) => statusOf(s) === "silent");
  const reporting = all.filter((s) => statusOf(s) === "reporting").length;
  return (
    <>
      <AutoRefresh />
      <PageHeader
        title="Agents"
        meta={
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <SilentBadge count={silent.length} />
            <span>
              {reporting} of {all.length}{" "}
              {all.length === 1 ? "agent" : "agents"} reporting
            </span>
          </span>
        }
      >
        <ButtonLink href="/servers/add" variant="primary">
          <Icon name="plus" />
          Add server
        </ButtonLink>
      </PageHeader>

      <SilentAlert silent={silent} versions={all.map((s) => s.agent_version)} />

      <AgentHealth servers={all} tokens={list.tokens} />

      <Card as="section" aria-label="Install an agent">
        <CardHeader>Install the agent</CardHeader>
        <CardBody>
          <p className="text-ink-muted">
            A server added under Servers, Add server gets the agent and its
            token from <code>install.sh</code>. To have another Docker host
            report its containers without joining, run the agent there by hand,
            with a token from below. It only connects out to Meridian, and reads
            Docker through its socket, read-only.
          </p>
          <CodeBlock code={list.install} label="shell" />
        </CardBody>
      </Card>

      <AgentsByServer servers={all} />

      <Tokens tokens={list.tokens} />
    </>
  );
};
