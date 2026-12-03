"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { AutoRefresh } from "@/components/auto-refresh";
import { ConfirmButton } from "@/components/confirm-button";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import { BeforeAfter } from "@/components/deployment/before-after";
import { RuntimeLogs } from "@/components/deployment/runtime-logs";
import { FactsCard, TimelineCard } from "@/components/deployment/summary";
import { cancellable } from "@/components/deployment-status";
import { Icon } from "@/components/icon";
import { Badge, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import {
  type Deployment,
  kindWords,
  StatusBadge,
  shownStatus
} from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { useAction } from "@/lib/api/action";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { cancelDeployment, redeploy, rollback } from "../../services/changes";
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
  const read = useQuery(queries.buildLog(id));
  const serviceId = read.data?.deployment.service_id;
  const owner = useQuery({
    ...queries.service(serviceId ?? 0),
    enabled: serviceId !== undefined
  });
  const list = useQuery({
    ...queries.deployments(serviceId ?? 0),
    enabled: serviceId !== undefined
  });
  const observability = useQuery(queries.observability());
  const isActive = owner.data?.active != null && owner.data.active.id === id;
  const logs = useQuery({
    ...queries.serviceLogs(serviceId ?? 0),
    enabled: serviceId !== undefined && isActive
  });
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

  const crumbs: Crumb[] = [{ label: "Projects", href: "/projects" }];
  if (owner.data) {
    const s = owner.data;
    crumbs.push({ label: s.project.name, href: `/projects/${s.project.id}` });
    crumbs.push({ label: s.name, href: `/services/${s.id}` });
    crumbs.push({ label: `Deployment #${id}` });
  }
  useCrumbs(crumbs);

  if (!read.data || !owner.data) return <Pending queries={[read, owner]} />;
  const d = read.data.deployment;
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
  const busy = back.isPending || again.isPending;

  return (
    <div className="flex flex-col gap-5">
      <AutoRefresh />
      <header className="flex flex-wrap items-start gap-4">
        <div className="flex min-w-0 flex-1 basis-80 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2.5">
            <span
              className="inline-grid size-8 shrink-0 place-items-center rounded-lg bg-raised text-ink-muted"
              aria-hidden="true"
            >
              <Icon name="deploying" />
            </span>
            <h1 className="text-lg/7 font-semibold tracking-tight">
              Deployment #{d.id}
            </h1>
            <StatusBadge status={shownStatus(d, activeId)} />
            <Badge>{kindWords[d.kind]}</Badge>
          </div>
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-ink-muted">
            <span>
              of <Link href={`/services/${service.id}`}>{service.name}</Link> in{" "}
              <Link href={`/projects/${service.project.id}`}>
                {service.project.name}
              </Link>
            </span>
            {d.commit_sha && (
              <>
                <span aria-hidden="true">·</span>
                <span className="font-mono text-xs">
                  {d.commit_sha.slice(0, 7)}
                </span>
              </>
            )}
            {d.commit_message && (
              <>
                <span aria-hidden="true">·</span>
                <span className="min-w-0 truncate">{d.commit_message}</span>
              </>
            )}
            <span aria-hidden="true">·</span>
            <span>
              made <TimeAgo time={d.created_at} />
            </span>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {cancellable(d.status) && (
            <Button
              type="button"
              variant="danger"
              disabled={cancel.isPending}
              onClick={() => cancel.mutate()}
            >
              Cancel
            </Button>
          )}
          {isActive && previous && (
            <ConfirmButton
              message={`Roll ${service.name} back to deployment ${previous.id}? Its image, settings and variables come back, and auto-deploy turns off so the next push can't undo it.`}
              disabled={busy}
              onConfirm={() => back.mutate(previous.id)}
            >
              Roll back to #{previous.id}
            </ConfirmButton>
          )}
          {isActive && (
            <ConfirmButton
              message={`Deploy ${service.name} again as it is set?`}
              variant="primary"
              disabled={busy}
              onConfirm={() => again.mutate(service.id)}
            >
              Redeploy this
            </ConfirmButton>
          )}
          {!isActive && wentLive && d.image !== "" && activeId != null && (
            <ConfirmButton
              message={`Roll ${service.name} back to deployment ${d.id}? Its image, settings and variables come back, and auto-deploy turns off so the next push can't undo it.`}
              disabled={busy}
              onConfirm={() => back.mutate(d.id)}
            >
              Roll back to this
            </ConfirmButton>
          )}
        </div>
      </header>
      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(420px,100%),1fr))] items-start gap-5">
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
        building={cancellable(d.status)}
        projectId={service.project.id}
      />
      <RuntimeLogs
        d={d}
        service={service}
        live={live}
        days={observability.data?.event_days}
      />
    </div>
  );
};
