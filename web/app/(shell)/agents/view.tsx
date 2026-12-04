"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { AgentsTable, LooseTokens } from "@/components/agents/agents-table";
import { ConnectAgent } from "@/components/agents/connect";
import { Summary } from "@/components/agents/summary";
import { AutoRefresh } from "@/components/auto-refresh";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";

// Agents: one line per server's agent (whether it is heard, its version, its
// token), the tokens no server holds, and a panel to connect another.
export const AgentsView = () => {
  useCrumbs([{ label: "Agents", href: "/agents" }]);
  const tokens = useQuery(queries.agentTokens());
  const servers = useQuery(queries.servers({}));
  const [connecting, setConnecting] = useState(false);
  if (!tokens.data || !servers.data) {
    return <Pending queries={[tokens, servers]} />;
  }
  const all = servers.data.servers;
  const list = tokens.data.tokens;
  return (
    <>
      <AutoRefresh />
      <PageHeader title="Agents" meta={<Summary servers={all} />}>
        <Button
          type="button"
          variant="primary"
          onClick={() => setConnecting(true)}
        >
          <Icon name="plus" />
          Connect an agent
        </Button>
      </PageHeader>

      <AgentsTable servers={all} tokens={list} />
      <LooseTokens tokens={list} />

      <ConnectAgent
        open={connecting}
        onClose={() => setConnecting(false)}
        install={tokens.data.install}
        tokens={list}
      />
    </>
  );
};
