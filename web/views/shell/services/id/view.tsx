import { AutoRefresh } from "@/components/auto-refresh";
import { Deployments } from "./deployments";
import { useDeployments, useService, useServiceCrumbs } from "./frame";

export const ServiceView = () => {
  const service = useService();
  const deployments = useDeployments();
  useServiceCrumbs();
  return (
    <>
      <AutoRefresh topics={[`service:${service.id}`]} />
      <Deployments service={service} deployments={deployments} />
    </>
  );
};
