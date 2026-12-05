"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useEffect } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { ConfirmButton } from "@/components/confirm-button";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import { BeforeAfter } from "@/components/deployment/before-after";
import { RuntimeLogs } from "@/components/deployment/runtime-logs";
import { FactsCard, TimelineCard } from "@/components/deployment/summary";
import { cancellable, DeploymentStatus } from "@/components/deployment-status";
import { Badge, PageHeader, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import { RollbackButton } from "@/components/service/active-deployment";
import {
  canRetry,
  canRollBack,
  type Deployment,
  kindWords,
  shownStatus
} from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { Truncate } from "@/components/ui/text";
import { useAction } from "@/lib/api/action";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { useFollowContainers } from "@/lib/use-live";
import {
  cancelDeployment,
  redeploy,
  retryDeployment,
  rollback
} from "../../services/changes";
import { BuildLog } from "./build-log";

// The deployment that ran before this one: the newest older one that went
// live with an image.
const before = (
  deployments: readonly Deployment[],
  d: Deployment
): Deployment | null => {
  return (
    deployments.find(
      (x) =>
        x.id < d.id &&
        x.image !== "" &&
        (x.status === "active" || x.status === "removed")
    ) ?? null
  );
};

// One deployment: what it is, its phases, how the service did before and
// after it went live, its build log, and its runtime logs.
export const DeploymentView = () => {
  const id = useIdParam();
  // The log (up to 1 MB) is read when the page opens, not on every refresh
  // of it: while the deployment builds, the live view streams it and reads
  // the kept copy on each connect itself, and once it is built it no longer
  // changes. The status comes from the service's deployments, which the
  // refresh reads anyway; when they say the build ended, the log is read
  // once more for its end.
  const read = useQuery({ ...queries.buildLog(id), meta: { history: true } });
  const serviceId = read.data?.deployment.service_id;
  const owner = useQuery({
    ...queries.service(serviceId ?? 0),
    enabled: serviceId !== undefined
  });
  const list = useQuery({
    ...queries.deployments(serviceId ?? 0),
    enabled: serviceId !== undefined
  });
  // The deployment as the service's list has it now; as the log read it
  // when it is older than the list's newest 50.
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
  const logs = useQuery({
    ...queries.serviceLogs(serviceId ?? 0),
    enabled: serviceId !== undefined && isActive
  });
  // It goes active before every server has reported its new containers:
  // the view follows them as they do.
  const containers = useQuery({
    ...queries.serviceLogContainers(serviceId ?? 0),
    enabled: serviceId !== undefined && isActive
  });
  useFollowContainers(
    queries.serviceLogs(serviceId ?? 0).queryKey,
    logs.data,
    containers.data
  );
  const cancel = useAction({
    run: () => cancelDeployment(id),
    done: () => ({ notice: `Deployment ${id} cancelled.` }),
    alert: true
  });
  const back = useAction({
    run: (to: number) => rollback(to),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });
  const again = useAction({
    run: (service: number) => redeploy(service),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });
  const retry = useAction({
    run: () => retryDeployment(id),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });

  const crumbs: Crumb[] = [{ label: "Projects", href: "/projects" }];
  if (owner.data) {
    const s = owner.data;
    crumbs.push({ label: s.project.name, href: `/projects/${s.project.id}` });
    crumbs.push({ label: s.name, href: `/services/${s.id}` });
    crumbs.push({ label: `Deployment #${id}` });
  }
  useCrumbs(crumbs);

  if (!read.data || !owner.data || !d) {
    return <Pending queries={[read, owner]} />;
  }
  const service = owner.data;
  const deployments = list.data?.deployments ?? [];
  const activeId = service.active?.id ?? null;
  const previous = before(deployments, d);
  // The service's live view stands for this deployment's lines only while
  // it is the one running and no newer one is rolling out beside it.
  const rolling = deployments.some(
    (x) => x.id > d.id && x.status === "deploying"
  );
  const live = isActive && !rolling ? (logs.data ?? null) : null;
  const wentLive =
    (d.status === "active" || d.status === "removed") && d.finished_at
      ? d.finished_at
      : null;
  const busy = back.isPending || again.isPending || retry.isPending;

  return (
    <div className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title={`Deployment #${d.id}`}
        icon="deploying"
        badge={
          <>
            <DeploymentStatus status={shownStatus(d, activeId)} />
            <Badge>{kindWords[d.kind]}</Badge>
          </>
        }
        meta={
          <>
            <span>
              of <Link href={`/services/${service.id}`}>{service.name}</Link> in{" "}
              <Link href={`/projects/${service.project.id}`}>
                {service.project.name}
              </Link>
            </span>
            {d.commit_sha && (
              <span className="font-mono">{d.commit_sha.slice(0, 7)}</span>
            )}
            {d.commit_message && (
              <Truncate
                text={d.commit_message}
                lines={2}
                className="max-w-prose"
              />
            )}
            <span>
              made <TimeAgo time={d.created_at} />
            </span>
          </>
        }
      >
        {cancellable(d.status) && (
          <ConfirmButton
            message="Cancel this deployment?"
            detail="The current deployment keeps serving."
            confirmLabel="Cancel deployment"
            variant="danger"
            disabled={cancel.isPending}
            onConfirm={() => cancel.mutate()}
          >
            Cancel
          </ConfirmButton>
        )}
        {list.data !== undefined &&
          canRetry(
            d,
            service.settings.source.kind === "repo",
            activeId,
            deployments
          ) && (
            <Button
              type="button"
              variant="primary"
              disabled={busy || retry.isSuccess}
              onClick={() => retry.mutate()}
            >
              Retry
            </Button>
          )}
        {isActive && previous?.image_available && (
          <RollbackButton
            service={service}
            to={previous.id}
            disabled={busy}
            onConfirm={() => back.mutate(previous.id)}
          >
            Roll back to #{previous.id}
          </RollbackButton>
        )}
        {/* With changes staged, the service page's Deploy changes is the one
            way to deploy: a redeploy would ship the saved variables but not
            the staged settings. */}
        {isActive && service.pending_changes === 0 && (
          <Button
            type="button"
            variant="primary"
            disabled={busy}
            onClick={() => again.mutate(service.id)}
          >
            Redeploy
          </Button>
        )}
        {!isActive && canRollBack(d) && activeId != null && (
          <RollbackButton
            service={service}
            to={d.id}
            disabled={busy}
            onConfirm={() => back.mutate(d.id)}
          >
            Roll back to this deployment
          </RollbackButton>
        )}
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
      {wentLive && (
        <BeforeAfter d={d} previous={previous} wentLive={wentLive} />
      )}
      <BuildLog
        d={d}
        log={read.data.log}
        truncated={read.data.truncated}
        building={cancellable(d.status) || logBehind}
        projectId={service.project.id}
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
