import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { isBehind, releaseOf } from "@/components/agents/versions";
import { AutoRefresh } from "@/components/auto-refresh";
import { useRange } from "@/components/charts/range-picker";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Badge, PageHeader } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";
import { pluralize } from "@/lib/text";
import { FleetLoad, useFleetLoadRead } from "./fleet-load";
import { FleetSummary, useFleetSummaryReads } from "./fleet-summary";
import { IssuesModal } from "./issues";
import { labelValues, ServersTable } from "./servers-table";

// Servers: every one that joined or reports, with what each is doing now.
export const ServersView = () => {
  useCrumbs([{ label: "Servers", href: "/servers" }]);
  const [range, setRange] = useRange();
  const [issuesFor, setIssuesFor] = useState<string | null>(null);
  const list = useQuery(queries.servers());
  const session = useQuery(queries.session());
  const figures = useFleetSummaryReads(range);
  const load = useFleetLoadRead(range);

  // The page shows once its figures and charts have answered too, so they
  // don't push the list down as they land.
  if (
    !list.data ||
    !session.data ||
    !settled([...Object.values(figures), load])
  ) {
    return <Pending queries={[list, session]} />;
  }

  const servers = list.data.servers;
  const silent = servers.filter((s) => s.stale).length;
  const regions = labelValues(servers, "region").length;
  const providers = labelValues(servers, "provider").length;
  const release = releaseOf(session.data.version);
  const agents = {
    release,
    behind: servers.filter((s) => isBehind(s.agent_version, release)).length
  };

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title="Servers"
        badge={
          silent > 0 && (
            <Badge tone="warn">
              <Icon name="warn" />
              {silent} silent
            </Badge>
          )
        }
        meta={
          <span>
            {pluralize(servers.length, "server")}
            {regions > 0 && ` in ${pluralize(regions, "region")}`}
            {providers > 0 && ` on ${pluralize(providers, "provider")}`}. A
            server that stops reporting is marked silent.
          </span>
        }
      >
        <ButtonLink href="/agents">Agents</ButtonLink>
        <ButtonLink href="/servers/add" variant="primary">
          <Icon name="plus" />
          Add server
        </ButtonLink>
      </PageHeader>

      <FleetSummary servers={servers} agents={agents} range={range} />
      <FleetLoad servers={servers} range={range} onRange={setRange} />
      <ServersTable
        servers={servers}
        release={release}
        onIssues={setIssuesFor}
      />
      <IssuesModal
        server={servers.find((s) => s.id === issuesFor)}
        release={release}
        onClose={() => setIssuesFor(null)}
      />
    </div>
  );
};
