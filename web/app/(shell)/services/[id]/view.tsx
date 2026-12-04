"use client";

import { AutoRefresh } from "@/components/auto-refresh";
import { Deployments } from "./deployments";
import { useDeployments, useService, useServiceCrumbs } from "./frame";

// A service's Deployments tab, the service page itself.
export const ServiceView = () => {
  const service = useService();
  const deployments = useDeployments();
  useServiceCrumbs();
  return (
    <>
      <AutoRefresh />
      <Deployments service={service} deployments={deployments} />
    </>
  );
};
