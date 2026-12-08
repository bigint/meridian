import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import { RuntimeLogs } from "@/components/deployment/runtime-logs";
import {
  Progress,
  ServersCard,
  SourceCard
} from "@/components/deployment/summary";
import { cancellable } from "@/components/deployment-status";
import { Pending, settled } from "@/components/pending";
import { rollbackTarget } from "@/components/service/deployment";
import { queries } from "@/lib/api/queries";
import type { ServiceDetail } from "@/lib/api/types";
import { useIdParam } from "@/lib/navigation";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";
import { shortId } from "@/lib/uuid";
import { BuildLog } from "./build-log";
import { DeploymentActions, useDeploymentActions } from "./deployment-actions";
import { DeploymentHeader } from "./deployment-header";
import { LogsCard, type LogTab } from "./logs-card";
import { useLiveLogs } from "./use-live-logs";

const useDeploymentCrumbs = (id: string, s: ServiceDetail | undefined) => {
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
  const [tab, setTab] = useState<LogTab | null>(null);

  useDeploymentCrumbs(id, owner.data);

  if (!read.data || !owner.data || !d || !settled([list, logs, containers])) {
    return (
      <div data-wide="">
        <Pending queries={[read, owner]} />
      </div>
    );
  }
  const service = owner.data;
  const deployments = list.data?.deployments ?? [];
  const activeId = service.active?.id ?? null;
  const target = isActive ? rollbackTarget(deployments, activeId) : null;
  // The live view shows this deployment's lines only while it runs and no newer one rolls out.
  const rolling = deployments.some(
    (x) => x.id > d.id && x.status === "deploying"
  );
  const live = isActive && !rolling ? (logs.data ?? null) : null;

  const building = cancellable(d.status) || logBehind;
  // Until a tab is picked, a build in progress or a failed one opens on its build log.
  const shownTab: LogTab =
    tab ?? (building || d.status === "failed" ? "build" : "runtime");
  const sources = live?.sources ?? [];

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh
        topics={[
          `deployment:${id}`,
          ...(serviceId ? [`service:${serviceId}`] : [])
        ]}
      />
      <DeploymentHeader
        d={d}
        service={service}
        deployments={deployments}
        activeId={activeId}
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
      </DeploymentHeader>
      <Progress
        d={d}
        deployments={deployments}
        activeId={activeId}
        onShowBuild={() => {
          setTab("build");
          document.getElementById("logs")?.scrollIntoView();
        }}
      />
      <div className="grid grid-cols-auto-lg items-start gap-5">
        {sources.length > 0 && <ServersCard containers={sources} />}
        <SourceCard d={d} service={service} deployments={deployments} />
      </div>
      <LogsCard
        tab={shownTab}
        onTab={setTab}
        runtime={
          <RuntimeLogs
            d={d}
            service={service}
            live={live}
            days={read.data.log_days}
          />
        }
        build={
          <BuildLog
            d={d}
            log={read.data.log}
            truncated={read.data.truncated}
            building={building}
          />
        }
      />
    </div>
  );
};
