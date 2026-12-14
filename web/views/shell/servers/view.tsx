import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { useRange } from "@/components/charts/range-picker";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Badge, PageHeader } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { isBehind, releaseOf } from "@/components/servers/versions";
import { ButtonLink } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";
import { can, useRole } from "@/lib/role";
import { pluralize } from "@/lib/text";
import { FleetLoad, useFleetLoadRead } from "./fleet-load";
import { FleetSummary, useFleetSummaryReads } from "./fleet-summary";
import { IssuesModal } from "./issues";
import { providerValues, regionValues, ServersTable } from "./servers-table";

export const ServersView = () => {
  const admin = can(useRole(), "admin");
  useCrumbs([{ label: "Servers", href: "/servers" }]);
  const [range, setRange] = useRange();
  const [issuesFor, setIssuesFor] = useState<string | null>(null);
  const list = useQuery(queries.servers());
  const session = useQuery(queries.session());
  const figures = useFleetSummaryReads(range);
  const load = useFleetLoadRead(range);

  // Waits for the figures and charts too, so they don't push the list down.
  if (
    !list.data ||
    !session.data ||
    !settled([...Object.values(figures), load])
  ) {
    return <Pending queries={[list, session]} />;
  }

  const servers = list.data.servers;
  const silent = servers.filter((s) => s.stale).length;
  const regions = regionValues(servers).length;
  const providers = providerValues(servers).length;
  const release = releaseOf(session.data.version);
  const agents = {
    release,
    behind: servers.filter((s) => isBehind(s.agent_version, release)).length
  };

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh topics={["fleet"]} />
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
        {admin && (
          <ButtonLink href="/servers/add" variant="primary">
            <Icon name="plus" />
            Add server
          </ButtonLink>
        )}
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
