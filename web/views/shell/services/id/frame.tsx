import { useQuery } from "@tanstack/react-query";
import { createContext, use } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { useCrumbs } from "@/components/crumbs";
import { Pending } from "@/components/pending";
import type { Deployment } from "@/components/service/deployment";
import { type PathTab, PathTabs } from "@/components/ui/path-tabs";
import { queries } from "@/lib/api/queries";
import type { ServiceDetail } from "@/lib/api/types";
import { useIdParam } from "@/lib/navigation";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";
import { PendingBanner } from "./pending-banner";
import { ServiceHeader } from "./service-header";

const ServiceContext = createContext<{
  service: ServiceDetail;
  deployments: Deployment[];
} | null>(null);

const useFrame = () => {
  const frame = use(ServiceContext);
  if (!frame) throw new Error("only for pages in ServiceFrame");
  return frame;
};

export const useService = (): ServiceDetail => useFrame().service;

export const useDeployments = (): Deployment[] => useFrame().deployments;

// The tab names go in the title; the page's tabs show them already.
export const useServiceCrumbs = (label?: string) => {
  const service = useService();
  useDocumentTitle(titleOf(label, service.name, "Service"));
  useCrumbs([
    { label: "Projects", href: "/projects" },
    {
      label: service.project.name,
      href: `/projects/${service.project.id}`
    },
    {
      label: service.name,
      href: `/services/${service.id}`,
      switch: { id: service.id, project: service.project.id }
    }
  ]);
};

export const ServiceFrame = ({ children }: { children: React.ReactNode }) => {
  const id = useIdParam();
  const read = useQuery(queries.service(id));
  const list = useQuery(queries.deployments(id));
  const service = read.data;
  const deployments = list.data?.deployments;
  if (!service || !deployments) {
    return (
      <div data-wide="">
        <Pending queries={[read, list]} />
      </div>
    );
  }
  // The Variables count comes with the service, so no value is read or decrypted.
  const tabs: PathTab[] = [
    { path: "", label: "Deployments" },
    { path: "metrics", label: "Metrics" },
    { path: "logs", label: "Logs" },
    {
      path: "variables",
      label: "Variables",
      count: service.variables_count
    },
    ...(service.volume ? [{ path: "volume", label: "Volume" }] : []),
    { path: "settings", label: "Settings" }
  ];

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh topics={[`service:${service.id}`]} />
      <ServiceHeader service={service} deployments={deployments} />
      <PathTabs label="Service" base={`/services/${service.id}`} tabs={tabs} />
      <PendingBanner service={service} deployments={deployments} />
      <ServiceContext value={{ service, deployments }}>
        {children}
      </ServiceContext>
    </div>
  );
};
