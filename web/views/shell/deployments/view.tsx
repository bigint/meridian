import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { Avatar } from "@/components/avatar";
import { useCrumbs } from "@/components/crumbs";
import { What } from "@/components/deployment/what";
import { cancellable, DeploymentStatus } from "@/components/deployment-status";
import { Link } from "@/components/link";
import { Badge, PageHeader, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import { duration, kindWords, took } from "@/components/service/deployment";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { EmptyRow, Table } from "@/components/ui/table";
import { NoValue } from "@/components/ui/text";
import { queries } from "@/lib/api/queries";
import { useSearchParams } from "@/lib/navigation";
import { shortId } from "@/lib/uuid";

type Filter = "all" | "running" | "failed";

// Each filter, its label, and the statuses it asks the API for (none is
// every status).
const filters: Record<Filter, { label: string; status: string }> = {
  all: { label: "All", status: "" },
  running: { label: "In progress", status: "queued,building,deploying" },
  failed: { label: "Failed", status: "failed" }
};

const isFilter = (value: string | null): value is Filter =>
  value !== null && value in filters;

const LIMIT = 100;

// Deployments: the newest across every project, newest first, filtered by
// ?status= (in progress or failed).
export const DeploymentsView = () => {
  useCrumbs([{ label: "Deployments", href: "/deployments" }]);
  const asked = useSearchParams().get("status");
  const filter: Filter = isFilter(asked) ? asked : "all";
  const list = useQuery(
    queries.recentDeployments({ status: filters[filter].status, limit: LIMIT })
  );
  if (!list.data) return <Pending queries={[list]} />;
  const deployments = list.data.deployments;

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title="Deployments"
        meta={<span>Every build and deploy across your projects.</span>}
      />
      <Card as="section" aria-labelledby="section-deployments">
        <CardHeader title="Newest" id="section-deployments">
          <Segmented as="nav" aria-label="Show">
            {(Object.keys(filters) as Filter[]).map((value) => (
              <Link
                key={value}
                href={
                  value === "all"
                    ? "/deployments"
                    : `/deployments?status=${value}`
                }
                aria-current={filter === value ? "true" : undefined}
                className={segmentClass()}
              >
                {filters[value].label}
              </Link>
            ))}
          </Segmented>
        </CardHeader>
        <div className="relative overflow-x-auto">
          <Table className="w-full">
            <thead>
              <tr>
                <th scope="col">Status</th>
                <th scope="col">Deployment</th>
                <th scope="col">Service</th>
                <th scope="col">Commit</th>
                <th scope="col">By</th>
                <th scope="col">Created</th>
                <th scope="col">Duration</th>
              </tr>
            </thead>
            <tbody>
              {deployments.map((d) => {
                const spent = took(d);
                const actor = d.actor ?? "Meridian";
                return (
                  <tr key={d.id}>
                    <td className="whitespace-nowrap">
                      <DeploymentStatus status={d.status} />
                    </td>
                    <th scope="row" className="whitespace-nowrap">
                      <Link
                        href={`/deployments/${d.id}`}
                        className="font-semibold"
                      >
                        #{shortId(d.id)}
                      </Link>{" "}
                      <Badge>{kindWords[d.kind]}</Badge>
                    </th>
                    <td className="whitespace-nowrap">
                      <Link
                        href={`/projects/${d.project.id}`}
                        className="text-ink-muted hover:text-ink"
                      >
                        {d.project.name}
                      </Link>
                      <span className="mx-1 text-ink-subtle">/</span>
                      <Link
                        href={`/services/${d.service.id}`}
                        className="font-medium text-ink hover:underline"
                      >
                        {d.service.name}
                      </Link>
                    </td>
                    <td className="w-full max-w-0 min-w-48">
                      <What deployment={d} />
                      {d.error && (
                        <div className="mt-0.5 text-xs text-ink-muted">
                          {d.error}
                        </div>
                      )}
                    </td>
                    <td>
                      <span
                        data-tooltip={actor}
                        // biome-ignore lint/a11y/noNoninteractiveTabindex: focus shows who made it as a tooltip
                        tabIndex={0}
                      >
                        <Avatar
                          name={actor}
                          email={d.actor_email ?? undefined}
                          small
                        />
                        <span className="sr-only">{actor}</span>
                      </span>
                    </td>
                    <td className="text-xs whitespace-nowrap">
                      <TimeAgo time={d.created_at} />
                    </td>
                    <td className="text-xs whitespace-nowrap text-ink">
                      {spent != null ? (
                        duration(spent)
                      ) : cancellable(d.status) || d.status === "deploying" ? (
                        "Running"
                      ) : (
                        <NoValue />
                      )}
                    </td>
                  </tr>
                );
              })}
              {deployments.length === 0 && (
                <EmptyRow columns={7}>
                  {filter === "all"
                    ? "No deployments yet."
                    : "No deployments match."}
                </EmptyRow>
              )}
            </tbody>
          </Table>
        </div>
        <CardFooter>
          The newest {LIMIT}. A service's own Deployments tab can cancel, retry
          and roll back.
        </CardFooter>
      </Card>
    </div>
  );
};
