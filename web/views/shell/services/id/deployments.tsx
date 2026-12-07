import { useState } from "react";
import { Spinner, settled } from "@/components/pending";
import { ActiveDeployment } from "@/components/service/active-deployment";
import {
  DeployTrends,
  useDeployTrendsReads
} from "@/components/service/deploy-trends";
import {
  type Deployment,
  rollbackTarget,
  toLive,
  took
} from "@/components/service/deployment";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { EmptyRow, Table } from "@/components/ui/table";
import type { components } from "@/lib/api/schema";
import { DeploymentRow, useRowActions } from "./deployment-row";

type Service = components["schemas"]["ServiceDetail"];

type Filter = "all" | "failed" | "rollback";
const filters: [Filter, string][] = [
  ["all", "All"],
  ["failed", "Failed or cancelled"],
  ["rollback", "Rollbacks"]
];

const keep: Record<Filter, (d: Deployment) => boolean> = {
  all: () => true,
  failed: (d) => d.status === "failed" || d.status === "cancelled",
  rollback: (d) => d.kind === "rollback"
};

export const Deployments = ({
  service,
  deployments
}: {
  service: Service;
  deployments: Deployment[];
}) => {
  const [filter, setFilter] = useState<Filter>("all");
  const actions = useRowActions();
  const { back } = actions;
  const activeId = service.active?.id ?? null;
  const active =
    deployments.find((d) => d.id === activeId) ?? service.active ?? null;
  const previous = rollbackTarget(deployments, activeId);
  const rows = deployments.filter(keep[filter]);
  // A replaced deployment's own time isn't known: it ran until it went live.
  const length = (d: Deployment) => took(d) ?? toLive(d, deployments);
  const longest = Math.max(60, ...deployments.map((d) => length(d) ?? 0));
  const trends = useDeployTrendsReads(deployments, active, previous);

  if (!settled([...trends])) return <Spinner />;

  return (
    <>
      {active && (
        <ActiveDeployment
          service={service}
          active={active}
          previous={previous}
          onRollback={(id) => back.mutate(id)}
          rollingBack={back.isPending || back.isSuccess}
        />
      )}
      <DeployTrends
        deployments={deployments}
        active={active}
        previous={previous}
      />
      <Card as="section" aria-labelledby="section-deployments">
        <CardHeader title="Deployments" id="section-deployments">
          <div className="flex flex-wrap items-center gap-2">
            <Segmented role="group" aria-label="Show">
              {filters.map(([value, label]) => (
                <button
                  key={value}
                  type="button"
                  aria-pressed={filter === value}
                  onClick={() => setFilter(value)}
                  className={segmentClass()}
                >
                  {label}
                </button>
              ))}
            </Segmented>
            <span className="text-xs text-ink-muted">
              {rows.length} of {deployments.length} shown
            </span>
          </div>
        </CardHeader>
        <div className="relative overflow-x-auto">
          <Table className="w-full">
            <thead>
              <tr>
                <th scope="col">Status</th>
                <th scope="col">Deployment</th>
                <th scope="col">Commit</th>
                <th scope="col">By</th>
                <th scope="col">Created</th>
                <th scope="col">Duration</th>
                <th scope="col" className="text-end">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((d) => (
                <DeploymentRow
                  key={d.id}
                  d={d}
                  service={service}
                  deployments={deployments}
                  activeId={activeId}
                  spent={length(d)}
                  longest={longest}
                  actions={actions}
                />
              ))}
              {rows.length === 0 && (
                <EmptyRow columns={7}>
                  {deployments.length === 0
                    ? "No deployments yet."
                    : "No deployments match."}
                </EmptyRow>
              )}
            </tbody>
          </Table>
        </div>
        <CardFooter>
          The newest 50. A rollback starts an older image again; a retry builds
          a failed commit again; a redeploy deploys the service again as it is
          set now.
        </CardFooter>
      </Card>
    </>
  );
};
