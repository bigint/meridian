"use client";

import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "next/navigation";
import { AutoRefresh } from "@/components/auto-refresh";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import { Pending } from "@/components/pending";
import { ServiceMetrics } from "@/components/service/metrics";
import { isStatus } from "@/lib/api/client";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { Deployments } from "./deployments";
import { hrefOf, ServiceHeader, tabLabels, tabOf } from "./service-header";
import { ServiceSettings } from "./settings";
import { Variables, VariablesNeedKey } from "./variables";

// A service: its deployments, metrics, variables and settings, one tab at
// a time. Logs are a page of their own, /services/<id>/logs.
export const ServiceView = () => {
  const id = useIdParam();
  const tab = tabOf(useSearchParams().get("tab") ?? undefined);
  const service = useQuery(queries.service(id));
  const list = useQuery(queries.deployments(id));
  // Decrypted values: read only on the Variables tab.
  const variables = useQuery({
    ...queries.variables(id),
    enabled: tab === "variables"
  });
  const crumbs: Crumb[] = [{ label: "Projects", href: "/projects" }];
  if (service.data) {
    const { project, name } = service.data;
    crumbs.push({ label: project.name, href: `/projects/${project.id}` });
    crumbs.push(
      tab === "deployments"
        ? { label: name }
        : { label: name, href: hrefOf(id, "deployments") }
    );
    if (tab !== "deployments") crumbs.push({ label: tabLabels[tab] });
  }
  useCrumbs(crumbs);
  if (!service.data || !list.data) {
    return <Pending queries={[service, list]} />;
  }
  const detail = service.data;
  const { deployments } = list.data;

  return (
    <div className="flex flex-col gap-5">
      <AutoRefresh />
      <ServiceHeader service={detail} deployments={deployments} tab={tab} />
      {tab === "deployments" && (
        <Deployments service={detail} deployments={deployments} />
      )}
      {tab === "metrics" && <ServiceMetrics serviceId={detail.id} />}
      {tab === "variables" &&
        (isStatus(variables.error, 409) ? (
          <VariablesNeedKey />
        ) : variables.data ? (
          <Variables service={detail} vars={variables.data.vars} />
        ) : (
          <Pending queries={[variables]} />
        ))}
      {tab === "settings" && (
        <ServiceSettings service={detail} deployments={deployments.length} />
      )}
    </div>
  );
};
