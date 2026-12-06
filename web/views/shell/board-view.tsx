import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { Attention } from "@/components/board/attention";
import { RANGE_NOTE } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { DeploysCard } from "@/components/overview/deploys-card";
import { stillFailed } from "@/components/overview/figures";
import { FleetCharts } from "@/components/overview/fleet-charts";
import { useFleetHourRead } from "@/components/overview/fleet-now";
import { FleetTiles } from "@/components/overview/fleet-tiles";
import { OverviewHead } from "@/components/overview/overview-head";
import { Section, SectionHeader, SectionTitle } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";

const FLEET_METRICS =
  "requests,errors_4xx,errors_5xx,p50,p95,p99,cpu_percent,memory,memory_percent";

// The overview: the fleet's figures and charts over a range, what needs
// attention and what is deploying.
export const BoardView = () => {
  useCrumbs([{ label: "Overview" }]);
  const [range, setRange] = useRange("24h");

  const read = useQuery(queries.board({}));
  const projects = useQuery(queries.projects());
  const servers = useQuery(queries.servers());
  const github = useQuery(queries.github());
  const integrations = useQuery(queries.integrations());
  const recent = useQuery(queries.recentDeployments({ limit: 100 }));
  const running = useQuery(
    queries.recentDeployments({ status: "queued,building,deploying" })
  );
  const summary = useQuery(queries.historySummary({ scope: "fleet", range }));
  // While history is unavailable (ClickHouse isn't answering), the other
  // history reads wait for it to answer rather than each asking and failing.
  const on = { enabled: historyCode(summary.error) === null };
  const series = useQuery({
    ...queries.historySeries({ scope: "fleet", metrics: FLEET_METRICS, range }),
    ...on
  });
  const byServer = useQuery({
    ...queries.historySeries({
      scope: "fleet",
      metrics: "cpu_percent",
      by: "server",
      range
    }),
    ...on
  });
  const hour = useFleetHourRead();

  // The page shows once everything that shapes it has answered.
  const board = read.data;
  const whole = settled([
    projects,
    servers,
    github,
    integrations,
    recent,
    running,
    summary,
    series,
    byServer,
    hour
  ]);
  if (!board || !whole) {
    return (
      <div data-wide="" className="flex flex-col gap-6">
        <Pending queries={[read]} />
      </div>
    );
  }

  // Getting started, in the order the README gives first run. Shown once
  // GitHub and Cloudflare are known, so a finished list doesn't flash.
  const cloudflare = integrations.data?.keys.find(
    (it) => it.key === "CLOUDFLARE_API_TOKEN"
  );
  const steps = [
    {
      title: "Connect GitHub",
      detail: "Add a token so Meridian can build your repos.",
      href: "/settings/github",
      done: github.data?.connected
    },
    {
      title: "Connect Cloudflare",
      detail: "Add a token so your services can be served on your domains.",
      href: "/settings/cloudflare",
      done: cloudflare?.set
    },
    {
      title: "Add a server",
      detail: "Run the join command on a server. Your services run on it.",
      href: "/servers/add",
      done: board.getting_started.reports
    },
    {
      title: "Create a project",
      detail: "From a GitHub repo, a Docker image, or empty.",
      href: "/projects/new",
      done: board.getting_started.projects
    },
    {
      title: "Deploy something",
      detail:
        "Meridian builds the repo and runs it; add a domain to put it live.",
      href: "/projects/new",
      done: board.getting_started.deploys
    }
  ];

  const failed = stillFailed(recent.data?.deployments ?? []).map(
    ({ failed: d, serving }) => ({
      id: d.id,
      service: d.service,
      error: d.error,
      serving: serving?.id
    })
  );
  const fleet = servers.data?.servers;
  const unavailable = historyCode(summary.error);

  return (
    <div data-wide="" className="flex flex-col gap-6">
      <AutoRefresh />
      <OverviewHead
        attention={board.attention.length + failed.length}
        services={projects.data?.projects.reduce(
          (sum, p) => sum + p.services_count,
          0
        )}
        projects={projects.data?.projects.length}
        servers={fleet?.length}
        reporting={fleet?.filter((s) => s.reporting && !s.stale).length}
        updatedAt={read.dataUpdatedAt}
      />

      {github.data && integrations.data && !steps.every((s) => s.done) && (
        <Section aria-labelledby="section-getting-started">
          <SectionHeader>
            <SectionTitle id="section-getting-started">
              Getting started
            </SectionTitle>
          </SectionHeader>
          <ol className="grid grid-cols-auto-sm gap-2">
            {steps.map((step, i) => (
              <li
                key={step.title}
                className={cx(
                  "flex gap-3 rounded-card border p-3",
                  step.done ? "border-line bg-surface" : "border-accent/40"
                )}
              >
                <span
                  className={cx(
                    "grid size-6 shrink-0 place-items-center rounded-full text-xs font-semibold",
                    step.done
                      ? "bg-ok-soft text-ok"
                      : "bg-accent text-accent-ink"
                  )}
                >
                  {step.done ? (
                    <Icon name="check" className="size-3.5" />
                  ) : (
                    i + 1
                  )}
                </span>
                <div>
                  {step.done ? (
                    <span className="font-medium text-ink-muted line-through">
                      <span className="sr-only">Done: </span>
                      {step.title}
                    </span>
                  ) : (
                    <Link href={step.href} className="font-medium text-ink">
                      {step.title}
                    </Link>
                  )}
                  <p className="mt-0.5 text-xs text-ink-muted">{step.detail}</p>
                </div>
              </li>
            ))}
          </ol>
        </Section>
      )}

      {/* No stats until a server is added: there is nothing to measure. */}
      {!fleet?.length ? null : unavailable ? (
        <HistoryState query={summary}>{null}</HistoryState>
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-3">
            <RangePicker value={range} onChange={setRange} />
            <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
          </div>
          <HistoryState query={summary}>
            {(data) => (
              <FleetTiles
                range={range}
                summary={data}
                series={series.data}
                deployments={recent.data?.deployments}
              />
            )}
          </HistoryState>
          <HistoryState query={series}>
            {(data) => (
              <FleetCharts
                range={range}
                series={data}
                byServer={byServer.data}
                summary={summary.data}
              />
            )}
          </HistoryState>
        </>
      )}

      <section className="grid grid-cols-auto-lg items-start gap-4">
        <Attention board={board} failed={failed} />
        {recent.data && running.data ? (
          <DeploysCard
            running={running.data.deployments}
            recent={recent.data.deployments}
          />
        ) : (
          <Pending queries={[recent, running]} />
        )}
      </section>
    </div>
  );
};
