import { useQueries, useQuery } from "@tanstack/react-query";
import { DeploymentStatus } from "@/components/deployment-status";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { EmptyState, TimeAgo } from "@/components/page";
import { ButtonLink } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/status";
import { Table, TableWrap } from "@/components/ui/table";
import { Truncate } from "@/components/ui/text";
import { queries } from "@/lib/api/queries";
import { deploymentLook } from "@/lib/states";
import { shortId } from "@/lib/uuid";
import type { ServiceSummary } from "./data";
import { useProject, useProjectCrumbs } from "./frame";
import { Tile } from "./parts";

// Where a service comes from, in one line: the image, or the repository,
// branch and root directory.
const sourceLine = (src: ServiceSummary["source"]): string => {
  if (src.kind === "image") return src.image ?? "";
  const root = src.root_dir && src.root_dir !== "/" ? ` · ${src.root_dir}` : "";
  return `${src.repo} · ${src.branch}${root}`;
};

// A project's Services tab: its services, one row each. The figures are
// on the Metrics tab.
export const ProjectServices = () => {
  const project = useProject();
  useProjectCrumbs();
  const services = project.services;
  const board = useQuery(queries.board({ project: project.id }));
  const deploys = useQueries({
    queries: services.map((s) => queries.deployments(s.id))
  });

  if (services.length === 0) {
    return (
      <EmptyState
        title="No services yet"
        icon="apps"
        action={
          <ButtonLink href={`/projects/${project.id}/new`}>
            Add a service
          </ButtonLink>
        }
      >
        Add one from a GitHub repo, which Meridian builds, or from an image.
      </EmptyState>
    );
  }

  const cells = board.data?.groups.flatMap((g) => g.cells) ?? [];
  const serverName = (id: string) =>
    board.data?.servers.find((s) => s.id === id)?.short_name ??
    `server #${shortId(id)}`;

  return (
    <TableWrap>
      <Table className="w-full">
        <thead>
          <tr>
            <th scope="col">Service</th>
            <th scope="col">Status</th>
            <th scope="col">Domain</th>
            <th scope="col">Runs on</th>
            <th scope="col" className="text-end">
              Last deploy
            </th>
          </tr>
        </thead>
        <tbody>
          {services.map((s, i) => {
            const mine = cells.filter((c) => c.service_id === s.id);
            const runsOn = mine.filter((c) => c.state !== "missing");
            const drifted = mine.some((c) => c.state === "drifted");
            const latest = deploys[i]?.data?.deployments[0];
            const look = latest ? deploymentLook(latest.status) : undefined;
            return (
              <tr key={s.id}>
                <th scope="row" className="max-w-80">
                  <div className="flex items-center gap-2.5">
                    <Tile
                      icon={s.source.kind === "image" ? "image" : "repo"}
                      label={
                        s.source.kind === "image"
                          ? "Docker image"
                          : "GitHub repository"
                      }
                    />
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <Link href={`/services/${s.id}`} className="truncate">
                        {s.name}
                      </Link>
                      <Truncate
                        text={sourceLine(s.source)}
                        mono
                        className="text-xs font-normal text-ink-muted"
                      />
                    </div>
                  </div>
                </th>
                <td className="whitespace-nowrap">
                  <span className="inline-flex items-center gap-2">
                    <DeploymentStatus status={s.status} />
                    {drifted && (
                      <span className="inline-flex items-center gap-1 text-xs text-warn">
                        <Icon name="warn" className="size-3.5" />
                        Drifted
                      </span>
                    )}
                  </span>
                </td>
                <td>
                  {s.domain ? (
                    <a href={`https://${s.domain}`} className="font-mono">
                      {s.domain}
                    </a>
                  ) : (
                    <span className="text-ink-faint">None</span>
                  )}
                </td>
                <td>
                  {runsOn.length === 0 ? (
                    <span className="text-ink-faint">Nowhere yet</span>
                  ) : (
                    runsOn.map((c, j) => (
                      <span key={c.server_id}>
                        {j > 0 && ", "}
                        <Link href={`/servers/${c.server_id}`}>
                          {serverName(c.server_id)}
                        </Link>
                      </span>
                    ))
                  )}
                </td>
                <td className="text-end whitespace-nowrap">
                  {latest && look ? (
                    <span className="inline-flex items-center gap-2">
                      <StatusDot tone={look.tone} label={look.label} />
                      <Link
                        href={`/deployments/${latest.id}`}
                        className="font-mono"
                      >
                        #{shortId(latest.id)}
                      </Link>
                      <span className="text-xs">
                        <TimeAgo time={latest.created_at} />
                      </span>
                    </span>
                  ) : (
                    <span className="text-ink-faint">None yet</span>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </Table>
    </TableWrap>
  );
};
