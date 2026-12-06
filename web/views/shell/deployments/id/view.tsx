import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { ConfirmButton } from "@/components/confirm-button";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import {
  BeforeAfter,
  useBeforeAfterReads
} from "@/components/deployment/before-after";
import { RuntimeLogs } from "@/components/deployment/runtime-logs";
import { FactsCard, TimelineCard } from "@/components/deployment/summary";
import { cancellable, DeploymentStatus } from "@/components/deployment-status";
import { Link } from "@/components/link";
import { Badge, PageHeader, TimeAgo } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { RollbackButton } from "@/components/service/active-deployment";
import {
  canRetry,
  canRollBack,
  type Deployment,
  kindWords,
  rollbackTarget,
  shownStatus,
  wentLive
} from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { Truncate } from "@/components/ui/text";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { useIdParam } from "@/lib/navigation";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";
import { useFollowContainers } from "@/lib/use-live";
import { shortId } from "@/lib/uuid";
import {
  cancelDeployment,
  redeploy,
  retryDeployment,
  rollback
} from "../../services/changes";
import { BuildLog } from "./build-log";

// The deployment that ran before this one, to compare it with: the newest
// older one that went live.
const before = (
  deployments: readonly Deployment[],
  d: Deployment
): Deployment | null => {
  return deployments.find((x) => x.id < d.id && wentLive(x)) ?? null;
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
    ...queries.service(serviceId ?? ""),
    enabled: serviceId !== undefined
  });
  const list = useQuery({
    ...queries.deployments(serviceId ?? ""),
    enabled: serviceId !== undefined
  });
  // The tab: "Deploy 4f2c1a9 · api · Meridian".
  const sha = read.data?.deployment.commit_sha;
  useDocumentTitle(
    owner.data &&
      titleOf(
        sha ? `Deploy ${sha.slice(0, 7)}` : `Deployment ${id}`,
        owner.data.name
      )
  );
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
    ...queries.serviceLogs(serviceId ?? ""),
    enabled: serviceId !== undefined && isActive
  });
  // It goes active before every server has reported its new containers:
  // the view follows them as they do.
  const containers = useQuery({
    ...queries.serviceLogContainers(serviceId ?? ""),
    enabled: serviceId !== undefined && isActive
  });
  useFollowContainers(
    queries.serviceLogs(serviceId ?? "").queryKey,
    logs.data,
    containers.data
  );
  const cancel = useAction({
    run: () => cancelDeployment(id),
    done: () => ({ notice: `Deployment ${id} cancelled.` }),
    alert: true
  });
  const back = useAction({
    run: (to: string) => rollback(to),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });
  const again = useAction({
    run: (service: string) => redeploy(service),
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
    crumbs.push({ label: `Deployment #${shortId(id)}` });
  }
  useCrumbs(crumbs);

  // The facts and the actions come from the service's list and its live
  // containers too, so the page waits for those as well and shows whole.
  // Before and after's reads, asked before the page shows so it can wait
  // for them too.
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
  // What Roll back starts: the same one the service page's active card
  // offers.
  const target = isActive ? rollbackTarget(deployments, activeId) : null;
  // The service's live view stands for this deployment's lines only while
  // it is the one running and no newer one is rolling out beside it.
  const rolling = deployments.some(
    (x) => x.id > d.id && x.status === "deploying"
  );
  const live = isActive && !rolling ? (logs.data ?? null) : null;
  const liveAt = wentLiveAt;
  const busy = back.isPending || again.isPending || retry.isPending;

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
        {list.data !== undefined && canRetry(d, service, deployments) && (
          <Button
            type="button"
            variant="primary"
            disabled={busy || retry.isSuccess}
            onClick={() => retry.mutate()}
          >
            Retry
          </Button>
        )}
        {target && (
          <RollbackButton
            service={service}
            to={target.id}
            disabled={busy}
            onConfirm={() => back.mutate(target.id)}
          >
            Roll back to #{shortId(target.id)}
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
      {liveAt && <BeforeAfter d={d} previous={previous} wentLive={liveAt} />}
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
