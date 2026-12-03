"use client";

import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "next/navigation";
import { AutoRefresh } from "@/components/auto-refresh";
import { AlertBox } from "@/components/page";
import { Pending } from "@/components/pending";
import { isStatus } from "@/lib/api/client";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { Deployments } from "./deployments";
import { ServiceHeader, tabOf } from "./service-header";
import { ServiceSettings } from "./settings";
import { Variables } from "./variables";

// A service: its deployments, variables and settings, one tab at a time.
// Logs are a page of their own, /services/<id>/logs.
export function ServiceView() {
  const id = useIdParam();
  const tab = tabOf(useSearchParams().get("tab") ?? undefined);
  const service = useQuery(queries.service(id));
  const list = useQuery(queries.deployments(id));
  const variables = useQuery({
    ...queries.variables(id),
    enabled: tab === "variables"
  });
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
      {tab === "variables" &&
        (isStatus(variables.error, 409) ? (
          <AlertBox tone="warn" title="Variables need MERIDIAN_SECRETS_KEY">
            <p>Meridian keeps them encrypted with it. Set it, then restart.</p>
          </AlertBox>
        ) : variables.data ? (
          <Variables serviceId={detail.id} vars={variables.data.vars} />
        ) : (
          <Pending queries={[variables]} />
        ))}
      {tab === "settings" && <ServiceSettings service={detail} />}
    </div>
  );
}
