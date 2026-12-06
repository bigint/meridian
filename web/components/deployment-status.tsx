import { Badge } from "@/components/page";
import { StatusBadge } from "@/components/ui/status";
import { type DeploymentState, deploymentLook } from "@/lib/states";

// A deployment's status as a badge, an icon and a word as well as a tint;
// "No deploys yet" when there is none.
export const DeploymentStatus = ({
  status
}: {
  status: DeploymentState | null;
}) => {
  if (!status) return <Badge>No deploys yet</Badge>;
  return <StatusBadge {...deploymentLook(status)} />;
};

// Whether a deployment of this status can still be cancelled.
export const cancellable = (status: string): boolean => {
  return status === "queued" || status === "building";
};
