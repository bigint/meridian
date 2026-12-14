import { ConfirmButton } from "@/components/confirm-button";
import { cancellable } from "@/components/deployment-status";
import { RollbackButton } from "@/components/service/active-deployment";
import {
  canRetry,
  canRollBack,
  type Deployment
} from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { useAction } from "@/lib/api/action";
import type { ServiceDetail } from "@/lib/api/types";
import { can, useRole } from "@/lib/role";
import { shortId } from "@/lib/uuid";
import {
  cancelDeployment,
  redeploy,
  retryDeployment,
  rollback
} from "../../services/changes";

type Service = ServiceDetail;

export const useDeploymentActions = (id: string) => {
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
  return { cancel, back, again, retry };
};

export const DeploymentActions = ({
  d,
  service,
  deployments,
  listed,
  isActive,
  activeId,
  target,
  actions: { cancel, back, again, retry }
}: {
  d: Deployment;
  service: Service;
  deployments: Deployment[];
  listed: boolean;
  isActive: boolean;
  activeId: string | null;
  target: Deployment | null;
  actions: ReturnType<typeof useDeploymentActions>;
}) => {
  const writes = can(useRole(), "member");
  const busy = back.isPending || again.isPending || retry.isPending;
  if (!writes) return null;
  return (
    <>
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
      {listed && canRetry(d, service, deployments) && (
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
      {/* With changes staged, only Deploy changes ships the staged settings. */}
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
    </>
  );
};
