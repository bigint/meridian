import { useQuery } from "@tanstack/react-query";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import { PinnedImage } from "@/components/deployment/image";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { ContainerStats } from "@/components/logs/container-stats";
import { LogStream } from "@/components/logs/log-stream";
import { PageHeader, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { StatusBadge } from "@/components/ui/status";
import { queries } from "@/lib/api/queries";
import { useIdParam } from "@/lib/navigation";
import type { Look } from "@/lib/states";
import { formatNumber, sentenceCase } from "@/lib/text";
import { clockUtc } from "@/lib/time";
import { shortId } from "@/lib/uuid";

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
  // A container's name embeds its service's and deployment's ids.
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
  const deploymentId = p.deployment_id;
  const state = p.state;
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
                {deploymentId != null && (
                  <>
                    {" · "}
                    <Link href={`/deployments/${deploymentId}`}>
                      deployment #{shortId(deploymentId)}
                    </Link>
                  </>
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
          <ButtonLink href={`/services/${p.service.id}/logs`}>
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
        targets={view.targets}
        name={title ?? p.name}
        history={null}
        foot={(c) =>
          `${formatNumber(c.shown)} of ${formatNumber(c.total)} lines. Streamed from the agent on ${p.server.name}.`
        }
      />
    </div>
  );
};
