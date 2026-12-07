import { Badge } from "@/components/page";
import { StatusBadge } from "@/components/ui/status";
import { type DeploymentState, deploymentLook } from "@/lib/states";

export const DeploymentStatus = ({
  status
}: {
  status: DeploymentState | null;
}) => {
  if (!status) return <Badge>No deploys yet</Badge>;
  return <StatusBadge {...deploymentLook(status)} />;
};

export const cancellable = (status: string): boolean => {
  return status === "queued" || status === "building";
};
