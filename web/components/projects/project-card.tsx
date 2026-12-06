import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { dotClass, StatusDot } from "@/components/ui/status";
import { pluralize } from "@/lib/text";
import { serviceLook } from "./data";
import { HealthBadge, Tile } from "./parts";
import { lastDeploy, type ProjectRow } from "./project-row";

// One project as a card: its health, services and newest deploy. Only the
// name is a link, stretched over the card, so the link's name is the
// project's and not every word on the card. What else takes the pointer or
// focus sits above it (relative z-1).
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
          <HealthBadge health={row.health} />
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
                  <span className="text-ink-muted">{look.word}</span>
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
