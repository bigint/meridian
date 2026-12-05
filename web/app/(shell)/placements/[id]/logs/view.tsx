"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import { PinnedImage } from "@/components/deployment/image";
import { Icon } from "@/components/icon";
import { ContainerStats } from "@/components/logs/container-stats";
import { LogStream } from "@/components/logs/log-stream";
import { PageHeader, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { StatusBadge } from "@/components/ui/status";
import { NoValue } from "@/components/ui/text";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import type { Look } from "@/lib/states";
import { formatNumber, sentenceCase } from "@/lib/text";
import { clockUtc } from "@/lib/time";
import { shortId } from "@/lib/uuid";

// How a container's Docker state and health check show: a tone, an icon and
// a word. One Docker doesn't name here shows as its own word, quietly.
const CONTAINER: Record<string, Look> = {
  running: { tone: "ok", icon: "check", label: "Running" },
  restarting: { tone: "warn", icon: "deploying", label: "Restarting" },
  exited: { tone: "bad", icon: "off", label: "Exited" },
  dead: { tone: "bad", icon: "bad", label: "Dead" },
  healthy: { tone: "ok", icon: "check", label: "Healthy" },
  starting: { tone: "info", icon: "queued", label: "Starting" },
  unhealthy: { tone: "bad", icon: "bad", label: "Unhealthy" }
};

const containerLook = (state: string | null): Look => {
  if (!state) return { tone: "mute", icon: "unknown", label: "Unknown" };
  return (
    CONTAINER[state] ?? {
      tone: "mute",
      icon: "unknown",
      label: sentenceCase(state)
    }
  );
};

type Deployment = components["schemas"]["Deployment"];

// A guess at the deployment that built a container whose placement names
// none (one from before Meridian recorded it): the only one with its image,
// or of several, the newest made before the container started. "unclear"
// when that still leaves none.
const guessBuilder = (
  deployments: Deployment[] | undefined,
  info: { image: string | null; started_at: string | null } | undefined
): Deployment | "unclear" | null => {
  if (!deployments || !info?.image) return null;
  const same = deployments.filter((d) => d.image === info.image);
  if (same.length <= 1) return same[0] ?? null;
  const started = info.started_at ? Date.parse(info.started_at) : Number.NaN;
  if (Number.isNaN(started)) return "unclear";
  const before = same
    .filter((d) => Date.parse(d.created_at) <= started)
    .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
  return before[0] ?? "unclear";
};

// One container: what it is and where, its numbers live, and its lines as
// they come.
export const PlacementLogsView = () => {
  const id = useIdParam();
  const read = useQuery(queries.placementLogs(id));
  const p = read.data?.placement;
  const server = useQuery({
    ...queries.server(p?.server.id ?? ""),
    enabled: p != null
  });
  const serviceId = p?.service?.id;
  const service = useQuery({
    ...queries.service(serviceId ?? ""),
    enabled: serviceId != null
  });
  const list = useQuery({
    ...queries.deployments(serviceId ?? ""),
    enabled: serviceId != null
  });
  // A container is named by the service it runs: its own name embeds the
  // service's and deployment's ids.
  const title = p?.service?.name ?? p?.name;
  const crumbs: Crumb[] = [{ label: "Servers", href: "/servers" }];
  if (p) {
    crumbs.push({ label: p.server.name, href: `/servers/${p.server.id}` });
    crumbs.push({ label: `${title} logs` });
  }
  useCrumbs(crumbs);

  const view = read.data;
  if (!view || !p) {
    return (
      <div data-wide="">
        <Pending queries={[read]} />
      </div>
    );
  }
  const info = server.data?.placements.find((x) => x.id === p.id);
  const deploymentId = p.deployment_id ?? info?.deployment_id ?? null;
  const guess =
    deploymentId == null ? guessBuilder(list.data?.deployments, info) : null;
  const state = p.state ?? info?.state ?? null;
  return (
    <div className="flex flex-col gap-5">
      <PageHeader
        title={title ?? p.name}
        icon="apps"
        mono={p.service == null}
        badge={
          <>
            <StatusBadge {...containerLook(state)} />
            {info?.health && <StatusBadge {...containerLook(info.health)} />}
          </>
        }
        meta={
          <>
            <span>
              on <Link href={`/servers/${p.server.id}`}>{p.server.name}</Link>
            </span>
            {p.service && (
              <span>
                <Link href={`/services/${p.service.id}`}>{p.service.name}</Link>
                {service.data && <> in {service.data.project.name}</>}
                {deploymentId != null ? (
                  <>
                    {" · "}
                    <Link href={`/deployments/${deploymentId}`}>
                      deployment #{shortId(deploymentId)}
                    </Link>
                  </>
                ) : guess === "unclear" ? (
                  <span
                    data-tooltip="Several deployments built this image"
                    // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the tooltip
                    tabIndex={0}
                  >
                    {" · "}built by deployment <NoValue label="unclear" />
                  </span>
                ) : (
                  guess && (
                    <span data-tooltip="This container's placement doesn't name its deployment: this one built the same image">
                      {" · "}built by{" "}
                      <Link href={`/deployments/${guess.id}`}>
                        deployment #{shortId(guess.id)}
                      </Link>{" "}
                      (matched by image)
                    </span>
                  )
                )}
              </span>
            )}
            {info?.image && <PinnedImage image={info.image} />}
            {info?.started_at && (
              <span>
                started {clockUtc(info.started_at)},{" "}
                <TimeAgo time={info.started_at} />
              </span>
            )}
          </>
        }
      >
        <ButtonLink href={`/servers/${p.server.id}`}>
          <Icon name="servers" />
          Server
        </ButtonLink>
        {p.service && (
          <ButtonLink href={`/services/${p.service.id}/logs`} prefetch={false}>
            <Icon name="logs" />
            All of {p.service.name}
          </ButtonLink>
        )}
      </PageHeader>
      {info?.container_id && p.running && (
        <ContainerStats
          serverId={p.server.id}
          containerId={info.container_id}
        />
      )}
      <LogStream
        view={view}
        name={title ?? p.name}
        history={null}
        foot={(c) =>
          `${formatNumber(c.shown)} of ${formatNumber(c.total)} lines. Streamed from the agent on ${p.server.name}.`
        }
      />
    </div>
  );
};
