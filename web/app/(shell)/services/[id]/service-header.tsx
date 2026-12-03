import Link from "next/link";
import { DeploymentStatus } from "@/components/deployment-status";
import { PageHeader } from "@/components/page";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import type { components } from "@/lib/api/schema";
import { PendingBanner } from "./pending-banner";

type Service = components["schemas"]["ServiceDetail"];
type Deployment = components["schemas"]["Deployment"];

export type Tab = "deployments" | "variables" | "settings" | "logs";

// tabOf reads the ?tab= of the service page; Deployments is the default.
export function tabOf(raw: string | undefined): Tab {
  return raw === "variables" || raw === "settings" ? raw : "deployments";
}

const tabs: [Tab, string][] = [
  ["deployments", "Deployments"],
  ["variables", "Variables"],
  ["settings", "Settings"],
  ["logs", "Logs"]
];

function hrefOf(id: number, tab: Tab): string {
  if (tab === "deployments") return `/services/${id}`;
  if (tab === "logs") return `/services/${id}/logs`;
  return `/services/${id}?tab=${tab}`;
}

// A service's title line, what waits to deploy, and its tabs.
export function ServiceHeader({
  service,
  deployments,
  tab
}: {
  service: Service;
  deployments: Deployment[];
  tab: Tab;
}) {
  return (
    <>
      <PageHeader
        title={service.name}
        meta={
          <>
            in{" "}
            <Link
              href={`/projects/${service.project.id}`}
              className="text-accent hover:underline"
            >
              {service.project.name}
            </Link>{" "}
            <DeploymentStatus status={deployments[0]?.status ?? null} />
            {service.domain && (
              <>
                {" "}
                <a
                  href={`https://${service.domain}`}
                  className="font-mono text-xs text-accent hover:underline"
                >
                  {service.domain}
                </a>
              </>
            )}
          </>
        }
      />
      <PendingBanner service={service} deployments={deployments} />
      <Segmented as="nav" aria-label="Service" className="self-start">
        {tabs.map(([value, label]) => (
          <Link
            key={value}
            href={hrefOf(service.id, value)}
            prefetch={value === "logs" ? false : undefined}
            className={segmentClass()}
            aria-current={tab === value ? "true" : undefined}
          >
            {label}
          </Link>
        ))}
      </Segmented>
    </>
  );
}
