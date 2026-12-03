"use client";

import Link from "next/link";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import {
  type Deployment,
  StatusBadge,
  shownStatus
} from "@/components/service/deployment";
import { Button, buttonClass } from "@/components/ui/button";
import { useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { redeploy } from "../changes";
import { PendingBanner } from "./pending-banner";

type Service = components["schemas"]["ServiceDetail"];

type Tab = "deployments" | "metrics" | "variables" | "settings" | "logs";

// tabOf reads the ?tab= of the service page; Deployments is the default.
export const tabOf = (raw: string | undefined): Tab => {
  return raw === "metrics" || raw === "variables" || raw === "settings"
    ? raw
    : "deployments";
};

export const tabLabels: Record<Tab, string> = {
  deployments: "Deployments",
  metrics: "Metrics",
  variables: "Variables",
  settings: "Settings",
  logs: "Logs"
};

const tabs: Tab[] = ["deployments", "metrics", "variables", "settings", "logs"];

export const hrefOf = (id: number, tab: Tab): string => {
  if (tab === "deployments") return `/services/${id}`;
  if (tab === "logs") return `/services/${id}/logs`;
  return `/services/${id}?tab=${tab}`;
};

// Where the running code comes from: "acme/storefront · main · a41f9c2", or
// the image.
const Origin = ({
  service,
  active
}: {
  service: Service;
  active: Deployment | null;
}) => {
  const { source } = service.settings;
  if (source.kind === "repo") {
    const parts = [source.repo, source.branch];
    if (active?.commit_sha) parts.push(active.commit_sha.slice(0, 7));
    return (
      <span className="font-mono">{parts.filter(Boolean).join(" · ")}</span>
    );
  }
  return (
    <span className="font-mono">{active?.image || source.image || "—"}</span>
  );
};

// A service's title line, its actions, what waits to deploy, and its tabs.
export const ServiceHeader = ({
  service,
  deployments,
  tab
}: {
  service: Service;
  deployments: Deployment[];
  tab: Tab;
}) => {
  const activeId = service.active?.id ?? null;
  const newest = deployments[0];
  // The newest deployment while one runs or failed; else the active one.
  const status = newest ? shownStatus(newest, activeId) : null;
  // The count beside Variables comes with the service: a count only, so no
  // value is read or decrypted to show it.
  const count = service.variables_count;
  const again = useAction({
    run: () => redeploy(service.id),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });

  return (
    <>
      <header className="flex flex-wrap items-start gap-4">
        <div className="flex min-w-0 flex-1 basis-80 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2.5">
            <span
              className="inline-grid size-8 shrink-0 place-items-center rounded-lg bg-raised text-ink-muted"
              aria-hidden="true"
            >
              <Icon name={service.settings.source.kind} />
            </span>
            <h1 className="text-xl/7 font-semibold tracking-tight">
              {service.name}
            </h1>
            <StatusBadge status={status} />
          </div>
          <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-xs text-ink-muted">
            <span>
              in{" "}
              <Link
                href={`/projects/${service.project.id}`}
                className="text-accent hover:underline"
              >
                {service.project.name}
              </Link>
            </span>
            {service.domain && (
              <a
                href={`https://${service.domain}`}
                className="text-accent hover:underline"
                rel="noreferrer"
                target="_blank"
              >
                {service.domain}
              </a>
            )}
            {service.server && (
              <span>
                on{" "}
                <Link
                  href={`/servers/${service.server.id}`}
                  className="text-accent hover:underline"
                >
                  {service.server.name}
                </Link>
              </span>
            )}
            <Origin service={service} active={service.active} />
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Link
            href={hrefOf(service.id, "logs")}
            prefetch={false}
            className={buttonClass()}
          >
            <Icon name="logs" />
            Logs
          </Link>
          <Button
            type="button"
            variant="primary"
            disabled={again.isPending || again.isSuccess}
            onClick={() => again.mutate()}
          >
            <Icon name="deploying" />
            Redeploy
          </Button>
        </div>
      </header>
      <nav
        aria-label="Service"
        className="flex gap-1 overflow-x-auto border-b border-line"
      >
        {tabs.map((value) => (
          <Link
            key={value}
            href={hrefOf(service.id, value)}
            prefetch={value === "logs" ? false : undefined}
            className={cx(
              "-mb-px inline-flex items-center gap-1.5 border-b-2 border-transparent px-3 py-2.5 font-medium whitespace-nowrap text-ink-muted hover:text-ink",
              "aria-[current=page]:border-accent aria-[current=page]:text-ink"
            )}
            aria-current={tab === value ? "page" : undefined}
          >
            {tabLabels[value]}
            {value === "variables" && <Badge>{count}</Badge>}
          </Link>
        ))}
      </nav>
      <PendingBanner service={service} deployments={deployments} />
    </>
  );
};
