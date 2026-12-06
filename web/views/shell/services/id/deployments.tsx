import { useState } from "react";
import { Avatar } from "@/components/avatar";
import { Meter } from "@/components/charts/meter";
import { ConfirmButton } from "@/components/confirm-button";
import { PinnedImage } from "@/components/deployment/image";
import { cancellable, DeploymentStatus } from "@/components/deployment-status";
import { Link } from "@/components/link";
import { Badge, TimeAgo } from "@/components/page";
import { Spinner, settled } from "@/components/pending";
import {
  ActiveDeployment,
  RollbackButton
} from "@/components/service/active-deployment";
import {
  DeployTrends,
  useDeployTrendsReads
} from "@/components/service/deploy-trends";
import {
  canRetry,
  canRollBack,
  type Deployment,
  duration,
  kindWords,
  liveAt,
  rollbackTarget,
  seconds,
  shownStatus,
  tookSeconds
} from "@/components/service/deployment";
import { Button, buttonClass } from "@/components/ui/button";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { EmptyRow, Table } from "@/components/ui/table";
import { NoValue } from "@/components/ui/text";
import { useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { shortId } from "@/lib/uuid";
import { cancelDeployment, retryDeployment, rollback } from "../changes";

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

// What a deployment ran: its commit, or for an image service its image. One
// line, cut to the column; the whole text is its tooltip.
const What = ({ deployment }: { deployment: Deployment }) => {
  if (deployment.commit_sha) {
    const message = deployment.commit_message?.split("\n")[0] ?? "";
    return (
      <div className="flex min-w-0 items-baseline gap-2">
        <code className="shrink-0 text-ink-muted">
          {deployment.commit_sha.slice(0, 7)}
        </code>
        <span
          className="min-w-0 truncate text-ink"
          data-tooltip={deployment.commit_message}
          // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the cut-off message
          tabIndex={0}
        >
          {message}
        </span>
      </div>
    );
  }
  if (deployment.image) {
    return <PinnedImage image={deployment.image} className="text-xs" />;
  }
  return <NoValue />;
};

// The Deployments tab: the active deployment, deploy trends, and the last
// 50 deployments, newest first, with Cancel, Retry and Roll back.
export const Deployments = ({
  service,
  deployments
}: {
  service: Service;
  deployments: Deployment[];
}) => {
  const [filter, setFilter] = useState<Filter>("all");
  const back = useAction({
    run: (id: string) => rollback(id),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });
  const retry = useAction({
    run: (id: string) => retryDeployment(id),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });
  const cancel = useAction({
    run: (id: string) => cancelDeployment(id),
    done: (_, id) => ({ notice: `Deployment ${id} cancelled.` }),
    alert: true
  });
  const activeId = service.active?.id ?? null;
  const active =
    deployments.find((d) => d.id === activeId) ?? service.active ?? null;
  const previous = rollbackTarget(deployments, activeId);
  const rows = deployments.filter(keep[filter]);
  // A replaced deployment's finished_at is when it was replaced: it took
  // until it went live.
  const took = (d: Deployment) =>
    d.status === "removed"
      ? seconds(d.created_at, liveAt(d, deployments))
      : tookSeconds(d);
  const longest = Math.max(60, ...deployments.map((d) => took(d) ?? 0));
  const trends = useDeployTrendsReads(deployments, active, previous);

  // The tab shows once the trends' figures have answered, so the card that
  // holds them doesn't grow and push the list down when they land.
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
              {rows.map((d) => {
                const shown = shownStatus(d, activeId);
                const spent = took(d);
                const actor = d.actor ?? "Meridian";
                return (
                  <tr key={d.id}>
                    <td className="whitespace-nowrap">
                      <DeploymentStatus status={shown} />
                    </td>
                    <th scope="row" className="whitespace-nowrap">
                      <Link
                        href={`/deployments/${d.id}`}
                        className="font-semibold"
                      >
                        #{shortId(d.id)}
                      </Link>{" "}
                      <Badge>{kindWords[d.kind]}</Badge>
                    </th>
                    <td className="w-full max-w-0 min-w-48">
                      <What deployment={d} />
                      {d.error && (
                        <div className="mt-0.5 text-xs text-ink-muted">
                          {d.error}
                        </div>
                      )}
                    </td>
                    <td>
                      <span
                        data-tooltip={actor}
                        // biome-ignore lint/a11y/noNoninteractiveTabindex: focus shows who made it as a tooltip
                        tabIndex={0}
                      >
                        <Avatar name={actor} small />
                        <span className="sr-only">{actor}</span>
                      </span>
                    </td>
                    <td className="text-xs whitespace-nowrap">
                      <TimeAgo time={d.created_at} />
                    </td>
                    <td className="whitespace-nowrap">
                      <div className="flex w-24 flex-col gap-1">
                        <span className="text-xs text-ink">
                          {spent != null ? (
                            duration(spent)
                          ) : cancellable(d.status) ||
                            d.status === "deploying" ? (
                            "Running"
                          ) : (
                            <NoValue />
                          )}
                        </span>
                        <Meter
                          value={spent}
                          max={longest}
                          tone={
                            shown === "failed"
                              ? "bad"
                              : shown === "active"
                                ? "ok"
                                : "line"
                          }
                          className="w-24"
                        />
                      </div>
                    </td>
                    <td className="text-end whitespace-nowrap">
                      <div className="inline-flex gap-1.5">
                        {cancellable(d.status) && (
                          <ConfirmButton
                            message="Cancel this build?"
                            detail="The current deployment keeps serving."
                            confirmLabel="Cancel build"
                            cancelLabel="Keep it"
                            variant="danger"
                            size="small"
                            disabled={cancel.isPending}
                            onConfirm={() => cancel.mutate(d.id)}
                          >
                            Cancel
                          </ConfirmButton>
                        )}
                        {canRetry(d, service, deployments) && (
                          <Button
                            type="button"
                            size="small"
                            disabled={retry.isPending || retry.isSuccess}
                            onClick={() => retry.mutate(d.id)}
                          >
                            Retry
                          </Button>
                        )}
                        {canRollBack(d) && d.id !== activeId && (
                          <RollbackButton
                            service={service}
                            to={d.id}
                            small
                            disabled={back.isPending || back.isSuccess}
                            onConfirm={() => back.mutate(d.id)}
                          >
                            Roll back
                          </RollbackButton>
                        )}
                        <Link
                          href={`/deployments/${d.id}`}
                          className={buttonClass("plain", "small")}
                        >
                          View logs
                        </Link>
                      </div>
                    </td>
                  </tr>
                );
              })}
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
