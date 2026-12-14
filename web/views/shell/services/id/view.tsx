import { Deployments } from "./deployments";
import { useDeployments, useService, useServiceCrumbs } from "./frame";

export const ServiceView = () => {
  const service = useService();
  const deployments = useDeployments();
  useServiceCrumbs();
  return <Deployments service={service} deployments={deployments} />;
};
