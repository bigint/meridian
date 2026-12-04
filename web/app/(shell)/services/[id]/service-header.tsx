"use client";

import Link from "next/link";
import { DeploymentStatus } from "@/components/deployment-status";
import { Icon } from "@/components/icon";
import { PageHeader } from "@/components/page";
import { type Deployment, shownStatus } from "@/components/service/deployment";
import { NodeLinks } from "@/components/service/node-links";
import { Button } from "@/components/ui/button";
import { NoValue } from "@/components/ui/text";
import { useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { pluralize } from "@/lib/text";
import { redeploy } from "../changes";

type Service = components["schemas"]["ServiceDetail"];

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
  const image = active?.image || source.image;
  return image ? <span className="font-mono">{image}</span> : <NoValue />;
};

// A service's title line and its actions.
export const ServiceHeader = ({
  service,
  deployments
}: {
  service: Service;
  deployments: Deployment[];
}) => {
  const activeId = service.active?.id ?? null;
  const newest = deployments[0];
  // The newest deployment while one runs or failed; else the active one.
  const status = newest ? shownStatus(newest, activeId) : null;
  const again = useAction({
    run: () => redeploy(service.id),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });

  return (
    <PageHeader
      title={service.name}
      icon={service.settings.source.kind}
      badge={<DeploymentStatus status={status} />}
      meta={
        <>
          <span>
            in{" "}
            <Link href={`/projects/${service.project.id}`}>
              {service.project.name}
            </Link>
          </span>
          {service.domain && (
            <a
              href={`https://${service.domain}`}
              rel="noreferrer"
              target="_blank"
            >
              {service.domain}
            </a>
          )}
          {service.nodes.length > 0 && (
            <span>
              on{" "}
              {service.nodes.length > 3 ? (
                pluralize(service.nodes.length, "node")
              ) : (
                <NodeLinks nodes={service.nodes} />
              )}
            </span>
          )}
          <Origin service={service} active={service.active} />
        </>
      }
    >
      <Button
        type="button"
        variant="primary"
        disabled={again.isPending || again.isSuccess}
        onClick={() => again.mutate()}
      >
        <Icon name="deploying" />
        Redeploy
      </Button>
    </PageHeader>
  );
};
