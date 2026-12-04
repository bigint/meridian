"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { ConfirmButton } from "@/components/confirm-button";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import { BeforeAfter } from "@/components/deployment/before-after";
import { RuntimeLogs } from "@/components/deployment/runtime-logs";
import { FactsCard, TimelineCard } from "@/components/deployment/summary";
import { cancellable, DeploymentStatus } from "@/components/deployment-status";
import { Badge, PageHeader, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import {
  type Deployment,
  kindWords,
  shownStatus
} from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { Truncate } from "@/components/ui/text";
import { useAction } from "@/lib/api/action";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { cancelDeployment, redeploy, rollback } from "../../services/changes";
import { BuildLog } from "./build-log";

// The statuses a deployment never leaves.
const FINAL: ReadonlySet<string> = new Set(["failed", "cancelled", "removed"]);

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
  // Once a deployment failed, was cancelled or was removed, neither its
  // log (up to 1 MB) nor its status changes again: it is read once, not on
  // every refresh of the page. An active one can still be removed.
  const [settled, setSettled] = useState(false);
  const read = useQuery({
    ...queries.buildLog(id),
    meta: settled ? { history: true } : undefined
  });
  const final = read.data != null && FINAL.has(read.data.deployment.status);
  if (final !== settled) setSettled(final);
  const serviceId = read.data?.deployment.service_id;
  const owner = useQuery({
    ...queries.service(serviceId ?? 0),
    enabled: serviceId !== undefined
  });
  const list = useQuery({
    ...queries.deployments(serviceId ?? 0),
    enabled: serviceId !== undefined
  });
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
          <Button
            type="button"
            variant="primary"
            disabled={busy}
            onClick={() => again.mutate(service.id)}
          >
            Redeploy
          </Button>
        )}
        {!isActive && wentLive && d.image !== "" && activeId != null && (
          <ConfirmButton
            message={`Roll ${service.name} back to deployment ${d.id}? Its image, settings and variables come back, and auto-deploy turns off so the next push can't undo it.`}
            disabled={busy}
            onConfirm={() => back.mutate(d.id)}
          >
            Roll back to this deployment
          </ConfirmButton>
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
        building={cancellable(d.status)}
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
