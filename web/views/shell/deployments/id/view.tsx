import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import {
  BeforeAfter,
  useBeforeAfterReads
} from "@/components/deployment/before-after";
import { RuntimeLogs } from "@/components/deployment/runtime-logs";
import { FactsCard, TimelineCard } from "@/components/deployment/summary";
import { cancellable, DeploymentStatus } from "@/components/deployment-status";
import { Badge, PageHeader } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import {
  type Deployment,
  kindWords,
  rollbackTarget,
  shownStatus,
  wentLive
} from "@/components/service/deployment";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { useIdParam } from "@/lib/navigation";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";
import { shortId } from "@/lib/uuid";
import { BuildLog } from "./build-log";
import { DeploymentActions, useDeploymentActions } from "./deployment-actions";
import { DeploymentMeta } from "./deployment-meta";
import { useLiveLogs } from "./use-live-logs";

const before = (
  deployments: readonly Deployment[],
  d: Deployment
): Deployment | null => {
  return deployments.find((x) => x.id < d.id && wentLive(x)) ?? null;
};

const useDeploymentCrumbs = (
  id: string,
  s: components["schemas"]["ServiceDetail"] | undefined
) => {
  const crumbs: Crumb[] = [{ label: "Projects", href: "/projects" }];
  if (s) {
    crumbs.push({ label: s.project.name, href: `/projects/${s.project.id}` });
    crumbs.push({ label: s.name, href: `/services/${s.id}` });
    crumbs.push({ label: `Deployment #${shortId(id)}` });
  }
  useCrumbs(crumbs);
};

export const DeploymentView = () => {
  const id = useIdParam();
  // Read once on open: the live view streams it while building, and it's fixed after.
  const read = useQuery({ ...queries.buildLog(id), meta: { history: true } });
  const serviceId = read.data?.deployment.service_id;
  const owner = useQuery({
    ...queries.service(serviceId ?? ""),
    enabled: serviceId !== undefined
  });
  const list = useQuery({
    ...queries.deployments(serviceId ?? ""),
    enabled: serviceId !== undefined
  });
  const sha = read.data?.deployment.commit_sha;
  useDocumentTitle(
    owner.data &&
      titleOf(
        sha ? `Deploy ${sha.slice(0, 7)}` : `Deployment ${id}`,
        owner.data.name
      )
  );
  // Falls back to the log's copy when older than the list's newest 50.
  const d =
    list.data?.deployments.find((x) => x.id === id) ?? read.data?.deployment;
  const readWhileBuilding =
    read.data != null && cancellable(read.data.deployment.status);
  const built = d != null && !cancellable(d.status);
  const logBehind = readWhileBuilding && built;
  const { refetch } = read;
  useEffect(() => {
    if (logBehind) void refetch();
  }, [logBehind, refetch]);
  const isActive = owner.data?.active != null && owner.data.active.id === id;
  const { logs, containers } = useLiveLogs(serviceId, isActive);
  const actions = useDeploymentActions(id);

  useDeploymentCrumbs(id, owner.data);

  const listed = list.data?.deployments ?? [];
  const wentLiveAt = d && wentLive(d) && d.finished_at ? d.finished_at : null;
  const compare = useBeforeAfterReads(
    d,
    d ? before(listed, d) : null,
    wentLiveAt
  );

  if (
    !read.data ||
    !owner.data ||
    !d ||
    !settled([list, logs, containers, ...compare])
  ) {
    return (
      <div data-wide="">
        <Pending queries={[read, owner]} />
      </div>
    );
  }
  const service = owner.data;
  const deployments = list.data?.deployments ?? [];
  const activeId = service.active?.id ?? null;
  const previous = before(deployments, d);
  const target = isActive ? rollbackTarget(deployments, activeId) : null;
  // The live view shows this deployment's lines only while it runs and no newer one rolls out.
  const rolling = deployments.some(
    (x) => x.id > d.id && x.status === "deploying"
  );
  const live = isActive && !rolling ? (logs.data ?? null) : null;
  const liveAt = wentLiveAt;

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title={`Deployment #${shortId(d.id)}`}
        icon="deploying"
        badge={
          <>
            <DeploymentStatus status={shownStatus(d, activeId)} />
            <Badge>{kindWords[d.kind]}</Badge>
          </>
        }
        meta={<DeploymentMeta d={d} service={service} />}
      >
        <DeploymentActions
          d={d}
          service={service}
          deployments={deployments}
          listed={list.data !== undefined}
          isActive={isActive}
          activeId={activeId}
          target={target}
          actions={actions}
        />
      </PageHeader>
      <div className="grid grid-cols-auto-lg items-start gap-5">
        <FactsCard
          d={d}
          service={service}
          deployments={deployments}
          containers={live?.sources ?? []}
        />
        <TimelineCard d={d} />
      </div>
      {liveAt && <BeforeAfter d={d} previous={previous} wentLive={liveAt} />}
      <BuildLog
        d={d}
        log={read.data.log}
        truncated={read.data.truncated}
        building={cancellable(d.status) || logBehind}
      />
      <RuntimeLogs
        d={d}
        service={service}
        live={live}
        days={read.data.log_days}
      />
    </div>
  );
};
