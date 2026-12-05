import Link from "next/link";
import { formatValue } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Sparkline } from "@/components/charts/sparkline";
import { Icon } from "@/components/icon";
import { dotClass, StatusDot } from "@/components/ui/status";
import { pluralize } from "@/lib/text";
import { shortDate } from "@/lib/time";
import { serviceLook } from "./data";
import { HealthBadge, Tile } from "./parts";
import { lastDeploy, type ProjectRow } from "./project-row";

// One project as a card: its health, services, a day of requests and its
// newest deploy. Only the name is a link, stretched over the card, so the
// link's name is the project's and not every word on the card. What else
// takes the pointer or focus sits above it (relative z-1).
export const ProjectCard = ({
  row,
  unavailable
}: {
  row: ProjectRow;
  // History is unavailable fleet-wide (ClickHouse isn't answering), which
  // the page already says.
  unavailable: boolean;
}) => {
  const { project, services } = row;
  const deploy = lastDeploy(row.newest);
  const failed = !unavailable && row.error !== null && row.error !== undefined;
  return (
    <div className="relative flex flex-col rounded-card border border-line bg-canvas hover:border-line-strong">
      {failed && (
        <div className="relative z-1 border-b border-line px-4 py-2">
          <HistoryState query={{ error: row.error, data: undefined }}>
            {() => null}
          </HistoryState>
        </div>
      )}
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
              {pluralize(project.services_count, "service")} · created{" "}
              {shortDate(project.created_at)}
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
        {!unavailable && !row.error && (
          <>
            <div className="flex flex-col gap-1">
              <div className="flex items-baseline justify-between gap-2 text-xs text-ink-muted">
                <span>Requests, 24h</span>
                <span className="text-sm font-semibold text-ink">
                  {formatValue(row.requests?.value, "count")}
                </span>
              </div>
              <Sparkline
                points={row.requests?.spark ?? []}
                className="block h-9 w-full"
                label={`${project.name} requests over 24 hours, ${formatValue(row.requests?.value, "count")} in all`}
              />
            </div>
            <div className="grid grid-cols-2 gap-3 text-xs text-ink-muted">
              <div className="flex justify-between">
                <span>CPU, 24h avg</span>
                <span className="text-ink">
                  {formatValue(row.cpu?.value, "cores")}
                </span>
              </div>
              <div className="flex justify-between">
                <span>Memory, 24h avg</span>
                <span className="text-ink">
                  {formatValue(row.memory?.value, "bytes")}
                </span>
              </div>
            </div>
          </>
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
