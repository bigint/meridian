import { Icon } from "@/components/icon";
import { badgeClass } from "@/components/ui/badge";
import { ButtonLink } from "@/components/ui/button";
import { pluralize } from "@/lib/text";
import { clock } from "./figures";

// The page's title, how many things need attention, the fleet in a line,
// and what to add next.
export const OverviewHead = ({
  attention,
  services,
  projects,
  servers,
  reporting,
  updatedAt
}: {
  attention: number;
  services?: number;
  projects?: number;
  servers?: number;
  reporting?: number;
  updatedAt: number;
}) => {
  return (
    <header className="flex flex-wrap items-start gap-4">
      <div className="flex min-w-0 flex-[1_1_20rem] flex-col gap-1">
        <div className="flex flex-wrap items-center gap-2.5">
          <h1 className="text-xl font-semibold tracking-tight">Overview</h1>
          {attention > 0 && (
            <span className={badgeClass("warn")}>
              <Icon name="warn" />
              {attention} need{attention === 1 ? "s" : ""} attention
            </span>
          )}
        </div>
        <p className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-xs text-ink-muted">
          {services !== undefined && servers !== undefined && (
            <span>
              {pluralize(services, "service")} on {pluralize(servers, "server")}
            </span>
          )}
          {projects !== undefined && (
            <span>{pluralize(projects, "project")}</span>
          )}
          {reporting !== undefined && servers !== undefined && (
            <span>
              {reporting} of {pluralize(servers, "server")} reporting
            </span>
          )}
          {updatedAt > 0 && <span>Updated {clock(updatedAt)}</span>}
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <ButtonLink href="/servers/add">
          <Icon name="servers" /> Add server
        </ButtonLink>
        <ButtonLink href="/projects/new" variant="primary">
          <Icon name="plus" /> New project
        </ButtonLink>
      </div>
    </header>
  );
};
