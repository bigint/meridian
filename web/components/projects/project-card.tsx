import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { TimeAgo } from "@/components/page";
import { dotClass, StatusDot } from "@/components/ui/status";
import type { LastDeploy, Project } from "@/lib/api/types";
import { deploymentLook, isBusy, type Look } from "@/lib/states";
import { pluralize } from "@/lib/text";
import { shortId } from "@/lib/uuid";
import { type ServiceSummary, serviceLook } from "./data";
import { HealthBadge, Tile } from "./parts";

export interface ProjectRow {
  project: Project;
  services: ServiceSummary[] | undefined;
  health: Look;
  newest: LastDeploy | undefined;
}

const lastDeploy = (d: LastDeploy | undefined) => {
  if (!d) return undefined;
  const look = deploymentLook(d.status);
  const when =
    d.status === "failed" ? (
      <>
        failed <TimeAgo time={d.created_at} />
      </>
    ) : isBusy(d.status) ? (
      <>{d.status} now</>
    ) : (
      <TimeAgo time={d.created_at} />
    );
  return {
    look,
    when,
    label: `${d.service_name} #${shortId(d.id)}`
  } as const;
};

// Only the name is a link, stretched over the card, so the link's name is the project's.
export const ProjectCard = ({ row }: { row: ProjectRow }) => {
  const { project, services } = row;
  const deploy = lastDeploy(row.newest);
  return (
    <div className="relative flex flex-col rounded-card border border-line bg-canvas hover:border-line-strong">
      <div className="flex flex-1 flex-col gap-3 p-4 pb-0">
        <div className="flex items-start gap-2.5">
          <Tile icon="projects" />
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <h2 className="truncate text-sm font-semibold">
              <Link
                href={`/projects/${project.id}`}
                className="text-ink after:absolute after:inset-0 after:rounded-card"
              >
                {project.name}
              </Link>
            </h2>
            <span className="text-xs text-ink-muted">
              {pluralize(project.services_count, "service")}
            </span>
          </div>
          {row.health.tone !== "ok" && <HealthBadge health={row.health} />}
        </div>
        {services && services.length > 0 && (
          <ul className="flex flex-wrap gap-1.5" aria-label="Services">
            {services.map((s) => {
              const look = serviceLook(s.status);
              return (
                <li
                  key={s.id}
                  className="inline-flex h-6 items-center gap-1.5 rounded-full border border-line px-2 text-xs"
                >
                  <span className={dotClass(look.tone)} aria-hidden="true" />
                  <b className="font-medium">{s.name}</b>
                  {s.status !== "active" && (
                    <span className="text-ink-muted">{look.word}</span>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </div>
      <div className="mt-3.5 flex items-center gap-2 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
        {deploy ? (
          <>
            <span className="relative z-1 inline-flex">
              <StatusDot tone={deploy.look.tone} label={deploy.look.label} />
            </span>
            <span className="min-w-0 truncate">
              Last deploy{" "}
              <span className="font-mono text-ink">{deploy.label}</span>
              {" · "}
              {deploy.when}
            </span>
          </>
        ) : (
          <span>No deploys yet</span>
        )}
        <Icon name="next" className="ms-auto size-3.5 shrink-0" />
      </div>
    </div>
  );
};
