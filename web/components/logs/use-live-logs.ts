import { useQuery } from "@tanstack/react-query";
import { queries } from "@/lib/api/queries";
import { useFollowContainers } from "@/lib/use-live";

export const useLiveLogs = (
  serviceId: string | undefined,
  isActive: boolean
) => {
  const logs = useQuery({
    ...queries.serviceLogs(serviceId ?? ""),
    enabled: serviceId !== undefined && isActive
  });
  // Read again once the containers differ from the ones streamed, so the stream follows deploys;
  // a deployment goes active before every server reports its new containers.
  const containers = useQuery({
    ...queries.serviceLogContainers(serviceId ?? ""),
    enabled: serviceId !== undefined && isActive
  });
  useFollowContainers(
    queries.serviceLogs(serviceId ?? "").queryKey,
    logs.data,
    containers.data
  );
  return { logs, containers };
};
