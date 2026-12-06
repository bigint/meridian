import { Link } from "@/components/link";
import { StatusDot } from "@/components/ui/status";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { NoValue } from "@/components/ui/text";
import { shortDate } from "@/lib/time";
import { serviceLook } from "./data";
import { HealthBadge } from "./parts";
import { lastDeploy, type ProjectRow } from "./project-row";

// The projects as a table, one row each. empty is what the body says when
// the filter leaves no row.
export const ProjectsTable = ({
  rows,
  empty
}: {
  rows: ProjectRow[];
  empty: React.ReactNode;
}) => {
  return (
    <TableWrap>
      <Table>
        <thead>
          <tr>
            <th scope="col">Project</th>
            <th scope="col">Services</th>
            <th scope="col">Health</th>
            <th scope="col">Last deploy</th>
            <th scope="col" className="text-end">
              Created
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.length === 0 && <EmptyRow columns={5}>{empty}</EmptyRow>}
          {rows.map((r) => {
            const deploy = lastDeploy(r.newest);
            return (
              <tr key={r.project.id}>
                <th scope="row">
                  <Link href={`/projects/${r.project.id}`}>
                    {r.project.name}
                  </Link>
                </th>
                <td>
                  {r.unread ? (
                    <NoValue label="Unknown" />
                  ) : (
                    <div className="flex flex-wrap gap-x-3 gap-y-1">
                      {r.services?.map((s) => (
                        <span
                          key={s.id}
                          className="inline-flex items-center gap-1.5"
                        >
                          <StatusDot
                            tone={serviceLook(s.status).tone}
                            label={serviceLook(s.status).word}
                          />
                          {s.name}
                        </span>
                      ))}
                    </div>
                  )}
                </td>
                <td>
                  <HealthBadge health={r.health} />
                </td>
                <td className="whitespace-nowrap">
                  {deploy ? (
                    <>
                      <Link
                        href={`/deployments/${deploy.id}`}
                        className="font-mono"
                      >
                        {deploy.label}
                      </Link>{" "}
                      <span className="text-xs">{deploy.when}</span>
                    </>
                  ) : (
                    <span className="text-ink-muted">None yet</span>
                  )}
                </td>
                <td className="text-end text-xs whitespace-nowrap">
                  {shortDate(r.project.created_at)}
                </td>
              </tr>
            );
          })}
        </tbody>
      </Table>
    </TableWrap>
  );
};
