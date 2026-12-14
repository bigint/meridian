import { ActorAvatar } from "@/components/avatar";
import { Meter } from "@/components/charts/meter";
import { ConfirmButton } from "@/components/confirm-button";
import { What } from "@/components/deployment/what";
import { cancellable, DeploymentStatus } from "@/components/deployment-status";
import { Link } from "@/components/link";
import { Badge, TimeAgo } from "@/components/page";
import { RollbackButton } from "@/components/service/active-deployment";
import {
  canRetry,
  canRollBack,
  type Deployment,
  duration,
  kindWords
} from "@/components/service/deployment";
import { Button, buttonClass } from "@/components/ui/button";
import { NoValue } from "@/components/ui/text";
import { useAction } from "@/lib/api/action";
import type { ServiceDetail } from "@/lib/api/types";
import { useCan } from "@/lib/role";
import { shortId } from "@/lib/uuid";
import { cancelDeployment, retryDeployment, rollback } from "../changes";

export const DeploymentActor = ({
  d
}: {
  d: Pick<Deployment, "actor" | "actor_email">;
}) => {
  const actor = d.actor ?? "Meridian";
  return (
    <span
      data-tooltip={actor}
      // biome-ignore lint/a11y/noNoninteractiveTabindex: focus shows who made it as a tooltip
      tabIndex={0}
    >
      <ActorAvatar actor={d.actor} email={d.actor_email} />
      <span className="sr-only">{actor}</span>
    </span>
  );
};

export const RunTime = ({
  d,
  spent
}: {
  d: Pick<Deployment, "status">;
  spent: number | null;
}) => {
  if (spent != null) return duration(spent);
  if (cancellable(d.status) || d.status === "deploying") return "Running";
  return <NoValue />;
};

export const useRowActions = () => {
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
  return { back, retry, cancel };
};

type RowActions = ReturnType<typeof useRowActions>;

export const DeploymentRow = ({
  d,
  service,
  deployments,
  activeId,
  spent,
  longest,
  actions
}: {
  d: Deployment;
  service: ServiceDetail;
  deployments: Deployment[];
  activeId: string | null;
  spent: number | null;
  longest: number;
  actions: RowActions;
}) => {
  return (
    <tr>
      <td className="whitespace-nowrap">
        <DeploymentStatus status={d.status} />
      </td>
      <th scope="row" className="whitespace-nowrap">
        <Link href={`/deployments/${d.id}`} className="font-semibold">
          #{shortId(d.id)}
        </Link>{" "}
        <Badge>{kindWords[d.kind]}</Badge>
      </th>
      <td className="w-full max-w-0 min-w-48">
        <What deployment={d} />
        {d.error && (
          <div className="mt-0.5 text-xs text-ink-muted">{d.error}</div>
        )}
      </td>
      <td>
        <DeploymentActor d={d} />
      </td>
      <td className="text-xs whitespace-nowrap">
        <TimeAgo time={d.created_at} />
      </td>
      <td className="whitespace-nowrap">
        <div className="flex w-24 flex-col gap-1">
          <span className="text-xs text-ink">
            <RunTime d={d} spent={spent} />
          </span>
          <Meter
            value={spent}
            max={longest}
            tone={
              d.status === "failed"
                ? "bad"
                : d.status === "active"
                  ? "ok"
                  : "line"
            }
            className="w-24"
          />
        </div>
      </td>
      <td className="text-end whitespace-nowrap">
        <RowButtons
          d={d}
          service={service}
          deployments={deployments}
          activeId={activeId}
          actions={actions}
        />
      </td>
    </tr>
  );
};

const RowButtons = ({
  d,
  service,
  deployments,
  activeId,
  actions: { back, retry, cancel }
}: {
  d: Deployment;
  service: ServiceDetail;
  deployments: Deployment[];
  activeId: string | null;
  actions: RowActions;
}) => {
  const writes = useCan("member");
  return (
    <div className="inline-flex gap-1.5">
      {writes && cancellable(d.status) && (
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
      {writes && canRetry(d, service, deployments) && (
        <Button
          type="button"
          size="small"
          disabled={retry.isPending || retry.isSuccess}
          onClick={() => retry.mutate(d.id)}
        >
          Retry
        </Button>
      )}
      {writes && canRollBack(d) && d.id !== activeId && (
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
  );
};
