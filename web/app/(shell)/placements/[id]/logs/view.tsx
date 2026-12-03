"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { ContainerStats } from "@/components/logs/container-stats";
import { LogStream } from "@/components/logs/log-stream";
import { Badge, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import { clock } from "@/components/service/deployment";
import { ButtonLink } from "@/components/ui/button";
import type { Tone } from "@/components/ui/tone";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";

const stateTone: Record<string, Tone> = {
  running: "ok",
  restarting: "warn",
  exited: "bad",
  dead: "bad"
};
const healthTone: Record<string, Tone> = {
  healthy: "ok",
  starting: "info",
  unhealthy: "bad"
};
const word = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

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
    ...queries.server(p?.server.id ?? 0),
    enabled: p != null
  });
  const serviceId = p?.app?.id;
  const service = useQuery({
    ...queries.service(serviceId ?? 0),
    enabled: serviceId != null
  });
  const list = useQuery({
    ...queries.deployments(serviceId ?? 0),
    enabled: serviceId != null
  });
  const crumbs: Crumb[] = [{ label: "Servers", href: "/servers" }];
  if (p) {
    crumbs.push({ label: p.server.name, href: `/servers/${p.server.id}` });
    crumbs.push({ label: `${p.name} logs` });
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
      <header className="flex flex-wrap items-start gap-4">
        <div className="flex min-w-0 flex-1 basis-80 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2.5">
            <span
              className="inline-grid size-8 shrink-0 place-items-center rounded-lg bg-raised text-ink-muted"
              aria-hidden="true"
            >
              <Icon name="apps" />
            </span>
            <h1 className="font-mono text-lg/7 font-semibold tracking-tight wrap-anywhere">
              {p.name}
            </h1>
            <Badge tone={stateTone[state ?? ""] ?? "mute"}>
              {state ? word(state) : "Unknown"}
            </Badge>
            {info?.health && (
              <Badge tone={healthTone[info.health] ?? "mute"}>
                {word(info.health)}
              </Badge>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-sm text-ink-muted">
            <span>
              on <Link href={`/servers/${p.server.id}`}>{p.server.name}</Link>
            </span>
            {p.app && (
              <span>
                <Link href={`/services/${p.app.id}`}>{p.app.name}</Link>
                {service.data && <> in {service.data.project.name}</>}
                {deploymentId != null ? (
                  <>
                    {" · "}
                    <Link href={`/deployments/${deploymentId}`}>
                      deployment #{deploymentId}
                    </Link>
                  </>
                ) : guess === "unclear" ? (
                  <span data-tooltip="Several deployments built this image">
                    {" · "}built by deployment —
                  </span>
                ) : (
                  guess && (
                    <span data-tooltip="This container's placement doesn't name its deployment: this one built the same image">
                      {" · "}built by{" "}
                      <Link href={`/deployments/${guess.id}`}>
                        deployment #{guess.id}
                      </Link>{" "}
                      (matched by image)
                    </span>
                  )
                )}
              </span>
            )}
            {info?.image && (
              <span className="font-mono text-xs">{info.image}</span>
            )}
            {info?.started_at && (
              <span>
                started {clock(info.started_at)},{" "}
                <TimeAgo time={info.started_at} />
              </span>
            )}
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <ButtonLink href={`/servers/${p.server.id}`}>
            <Icon name="servers" />
            Server
          </ButtonLink>
          {p.app && (
            <ButtonLink href={`/services/${p.app.id}/logs`} prefetch={false}>
              <Icon name="logs" />
              All of {p.app.name}
            </ButtonLink>
          )}
        </div>
      </header>
      {info?.container_id && p.running && (
        <ContainerStats
          serverId={p.server.id}
          containerId={info.container_id}
        />
      )}
      <LogStream
        view={view}
        name={p.name}
        history={null}
        foot={(c) =>
          `${c.shown.toLocaleString("en-US")} of ${c.total.toLocaleString("en-US")} lines. Streamed from the agent on ${p.server.name}.`
        }
      />
    </div>
  );
};
