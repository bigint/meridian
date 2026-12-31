import { useQuery } from "@tanstack/react-query";
import { VersionCell } from "@/components/board/state";
import { formatValue } from "@/components/charts/format";
import { shortImage } from "@/components/deployment/image";
import { DeploymentStatus } from "@/components/deployment-status";
import { Flag } from "@/components/flag";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Badge, TimeAgo } from "@/components/page";
import { PendingPart } from "@/components/pending";
import { Button, ButtonLink } from "@/components/ui/button";
import { IconButton } from "@/components/ui/icon-button";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { BoardServer } from "@/lib/api/types";
import { useCan } from "@/lib/role";
import { isBusy } from "@/lib/states";
import { pluralize } from "@/lib/text";
import { shortId } from "@/lib/uuid";
import { applyChanges, redeploy } from "@/views/shell/services/changes";
import { lookOf, type ServiceRow, StatePill, shortSource } from "./canvas-node";
import { groupByPlace, type Place } from "./where";

// Deployments listed under the active one.
const RECENT = 4;

const pageLink =
  "border-b-2 border-transparent px-1.5 py-2 text-[13px] whitespace-nowrap text-ink-muted no-underline hover:border-line-strong hover:text-ink";

const Heading = ({ children }: { children: React.ReactNode }) => (
  <h3 className="text-sm font-semibold">{children}</h3>
);

/** A service picked on the canvas: what runs, where, and what's staged. */
export const CanvasPanel = ({
  row,
  places,
  servers,
  onClose
}: {
  row: ServiceRow;
  places: Map<string, Place>;
  servers: Map<string, BoardServer>;
  onClose: () => void;
}) => {
  const { service, cells } = row;
  const id = service.id;
  const writes = useCan("member");
  const detail = useQuery(queries.service(id));
  const list = useQuery(queries.deployments(id));
  const deploy = useAction({
    run: () => applyChanges(id),
    done: () => ({ notice: `Deploying ${service.name}'s changes.` }),
    alert: true
  });
  const again = useAction({
    run: () => redeploy(id),
    done: () => ({ notice: `Redeploying ${service.name}.` }),
    alert: true
  });
  const pending = detail.data?.pending_changes ?? 0;
  const active = detail.data?.active ?? null;
  const deployments = list.data?.deployments ?? [];
  const recent = deployments
    .filter((d) => d.id !== active?.id)
    .slice(0, RECENT);
  const byServer = new Map(cells.map((c) => [c.server_id, c]));
  const groups = groupByPlace(
    cells.map((c) => c.server_id),
    places
  );
  const busy = deploy.isPending || again.isPending || isBusy(service.status);
  const pages = [
    { path: "", label: "Deployments" },
    { path: "/metrics", label: "Metrics" },
    { path: "/logs", label: "Logs" },
    { path: "/variables", label: "Variables" },
    ...(service.volume ? [{ path: "/volume", label: "Volume" }] : []),
    { path: "/settings", label: "Settings" }
  ];

  return (
    <aside
      aria-label={service.name}
      className="absolute inset-y-4 end-4 z-20 flex w-96 max-w-[calc(100%-2rem)] flex-col overflow-hidden rounded-lg border border-line bg-canvas shadow-lg"
    >
      <div className="flex flex-col gap-1 px-4 pt-4">
        <div className="flex items-center gap-2">
          <h2 className="min-w-0 truncate text-lg/6 font-semibold tracking-tight">
            {service.name}
          </h2>
          <StatePill {...lookOf(service)} large />
          <IconButton
            icon="close"
            label="Close"
            className="ms-auto -me-2"
            onClick={onClose}
          />
        </div>
        <span className="truncate text-xs text-ink-muted">
          {shortSource(service)}
        </span>
        {service.domain && (
          <a
            href={`https://${service.domain}`}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1.5 self-start text-xs text-ink-muted no-underline hover:text-ink"
          >
            <Icon name="external" size={12} />
            {service.domain}
          </a>
        )}
      </div>
      <nav
        aria-label={`${service.name}'s pages`}
        className="mt-3 flex gap-0.5 overflow-x-auto border-b border-line px-3"
      >
        {pages.map((p) => (
          <Link
            key={p.label}
            href={`/services/${id}${p.path}`}
            className={pageLink}
          >
            {p.label}
          </Link>
        ))}
      </nav>

      <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto p-4">
        {!detail.data ? (
          <PendingPart queries={[detail]} what="this service" />
        ) : (
          <>
            {pending > 0 && (
              <div className="flex flex-col gap-2 rounded-card border border-dashed border-line-strong bg-surface p-3 text-sm">
                <span className="font-medium">
                  {pluralize(pending, "staged change")}
                </span>
                <span className="text-xs text-ink-muted">
                  Saved but not running. Nothing changes until you deploy them.
                </span>
                <div className="flex gap-2">
                  {writes && (
                    <Button
                      type="button"
                      size="small"
                      variant="primary"
                      disabled={busy}
                      onClick={() => deploy.mutate()}
                    >
                      <Icon name="deploying" />
                      Deploy changes
                    </Button>
                  )}
                  <ButtonLink href={`/services/${id}`} size="small">
                    Review
                  </ButtonLink>
                </div>
              </div>
            )}

            <section className="flex flex-col gap-2">
              <Heading>Active deployment</Heading>
              {active ? (
                <Link
                  href={`/deployments/${active.id}`}
                  className="flex flex-col gap-1 rounded-card border border-line p-3 text-ink no-underline hover:border-ink-subtle"
                >
                  <span className="line-clamp-2 font-medium wrap-anywhere">
                    {active.commit_message ||
                      (active.image && shortImage(active.image)) ||
                      "No commit"}
                  </span>
                  <span className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-xs text-ink-muted">
                    <span className="font-mono">#{shortId(active.id)}</span>
                    {active.commit_sha && (
                      <span className="font-mono">
                        {active.commit_sha.slice(0, 7)}
                      </span>
                    )}
                    {active.branch && <span>{active.branch}</span>}
                    <TimeAgo time={active.finished_at ?? active.created_at} />
                  </span>
                </Link>
              ) : (
                <p className="text-sm text-ink-muted">Nothing is live yet.</p>
              )}
            </section>

            <section className="flex flex-col gap-2">
              <Heading>Servers</Heading>
              {groups.length === 0 ? (
                <p className="text-sm text-ink-muted">
                  It runs on no server yet.
                </p>
              ) : (
                <ul className="flex flex-col overflow-hidden rounded-card border border-line">
                  {groups.map(({ place, ids }) => (
                    <li
                      key={place.key}
                      className="border-line not-first:border-t"
                    >
                      <span className="flex items-center gap-1.5 bg-surface px-3 py-1.5 text-xs text-ink-muted">
                        {place.country && <Flag code={place.country} />}
                        {place.name}
                      </span>
                      <ul>
                        {ids.map((serverId) => {
                          const cell = byServer.get(serverId);
                          const server = servers.get(serverId);
                          return (
                            <li
                              key={serverId}
                              className="flex items-center justify-between gap-3 border-t border-line px-3 py-2"
                            >
                              <Link
                                href={`/servers/${serverId}`}
                                className="truncate font-mono text-xs text-ink no-underline hover:underline"
                              >
                                {server?.name ?? shortId(serverId)}
                              </Link>
                              {cell && (
                                <VersionCell
                                  cell={cell}
                                  service={service}
                                  server={server}
                                />
                              )}
                            </li>
                          );
                        })}
                      </ul>
                    </li>
                  ))}
                </ul>
              )}
            </section>

            {service.volume && (
              <section className="flex flex-col gap-2">
                <Heading>Volume</Heading>
                <Link
                  href={`/services/${id}/volume`}
                  className="flex items-center gap-2 rounded-card border border-line px-3 py-2 text-xs text-ink-muted no-underline hover:border-ink-subtle"
                >
                  <Icon name="disk" size={14} />
                  <span className="truncate font-mono text-ink">
                    {service.volume.path}
                  </span>
                  <span className="ms-auto tabular-nums">
                    {service.volume.used_bytes === null
                      ? "Not measured yet"
                      : formatValue(service.volume.used_bytes, "bytes")}
                  </span>
                </Link>
              </section>
            )}

            {recent.length > 0 && (
              <section className="flex flex-col gap-2">
                <Heading>Earlier deployments</Heading>
                <ul className="flex flex-col gap-1">
                  {recent.map((d) => (
                    <li key={d.id}>
                      <Link
                        href={`/deployments/${d.id}`}
                        className="flex items-center gap-2 rounded-md px-1 py-1 text-xs text-ink-muted no-underline hover:bg-raised"
                      >
                        <DeploymentStatus status={d.status} />
                        <span className="min-w-0 flex-1 truncate text-ink">
                          {d.commit_message ||
                            (d.image && shortImage(d.image)) ||
                            "No commit"}
                        </span>
                        <Badge mono>{shortId(d.id)}</Badge>
                      </Link>
                    </li>
                  ))}
                </ul>
              </section>
            )}
          </>
        )}
      </div>

      <div className="flex gap-2 border-t border-line p-3">
        <ButtonLink href={`/services/${id}`} block>
          Open service
        </ButtonLink>
        {writes && pending === 0 && active && (
          <Button
            type="button"
            variant="primary"
            block
            disabled={busy}
            onClick={() => again.mutate()}
          >
            <Icon name="deploying" />
            Redeploy
          </Button>
        )}
      </div>
    </aside>
  );
};
