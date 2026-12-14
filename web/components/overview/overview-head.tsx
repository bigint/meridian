import { Icon } from "@/components/icon";
import { Badge, PageHeader } from "@/components/page";
import { ButtonLink } from "@/components/ui/button";
import { can, useRole } from "@/lib/role";
import { pluralize } from "@/lib/text";
import { clockUtc } from "@/lib/time";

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
  const role = useRole();
  return (
    <PageHeader
      title="Overview"
      badge={
        attention > 0 && (
          <Badge tone="warn">
            <Icon name="warn" />
            {attention} need{attention === 1 ? "s" : ""} attention
          </Badge>
        )
      }
      meta={
        <>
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
          {updatedAt > 0 && <span>Updated {clockUtc(updatedAt)}</span>}
        </>
      }
    >
      {can(role, "admin") && (
        <ButtonLink href="/servers/add">
          <Icon name="servers" /> Add server
        </ButtonLink>
      )}
      {can(role, "member") && (
        <ButtonLink href="/projects/new" variant="primary">
          <Icon name="plus" /> New project
        </ButtonLink>
      )}
    </PageHeader>
  );
};
