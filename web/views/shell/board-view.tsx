import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { Attention } from "@/components/board/attention";
import {
  SelectFilter,
  TextFilter,
  useFilter
} from "@/components/board/filters";
import {
  Matrix,
  type ServerCpu,
  type ServiceRequests
} from "@/components/board/matrix";
import { Pagination } from "@/components/board/pagination";
import { CellKey, StateChips } from "@/components/board/state";
import { RANGE_NOTE } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { DeploysCard } from "@/components/overview/deploys-card";
import { last, stillFailed, values } from "@/components/overview/figures";
import { FleetCharts } from "@/components/overview/fleet-charts";
import { useFleetHourRead } from "@/components/overview/fleet-now";
import { FleetTiles } from "@/components/overview/fleet-tiles";
import { OverviewHead } from "@/components/overview/overview-head";
import {
  EmptyState,
  Section,
  SectionHeader,
  SectionTitle
} from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { averageRate } from "@/components/traffic/series";
import { ButtonLink } from "@/components/ui/button";
import { Filters } from "@/components/ui/field";
import { Disclosure } from "@/components/ui/reveal";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { LABELS, pathWith } from "@/lib/drift";
import { useSearchParams } from "@/lib/navigation";
import { pluralize, sentenceCase } from "@/lib/text";
import { asId } from "@/lib/uuid";

const KEYS = [
  "project",
  "q",
  "state",
  "group",
  "view",
  "page",
  "region",
  "provider",
  "role",
  "range"
] as const;
const LABEL_KEYS = ["region", "provider", "role"] as const;
const FLEET_METRICS =
  "requests,errors_4xx,errors_5xx,p50,p95,p99,cpu_percent,memory,memory_percent";

// The overview: the fleet's figures and charts over a range, what needs
// attention and what is deploying, then every service on every server.
export const BoardView = ({ path }: { path: string }) => {
  useCrumbs([{ label: "Overview" }]);
  const search = useSearchParams();
  const query: Record<string, string | undefined> = {};
  for (const key of KEYS) query[key] = search.get(key) ?? undefined;
  const page = Number.parseInt(query.page ?? "", 10);
  const project = asId(query.project);
  const [range, setRange] = useRange("24h");
  const filter = useFilter(query);

  const read = useQuery(
    queries.board({
      project,
      q: query.q,
      state: query.state,
      group: query.group,
      view: query.view,
      page: Number.isSafeInteger(page) ? page : undefined,
      region: query.region,
      provider: query.provider,
      role: query.role
    })
  );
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
  // The servers grid's CPU column: the last hour, whatever the range, so
  // its figure is now. Asked only while that grid shows.
  const cpuNow = useQuery({
    ...queries.historySeries({
      scope: "fleet",
      metrics: "cpu_percent",
      by: "server",
      range: "1h"
    }),
    enabled: on.enabled && read.data?.view === "servers"
  });
  const byService = useQuery({
    ...queries.historySeries({
      scope: "fleet",
      metrics: "requests",
      by: "service",
      range: "24h"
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
    cpuNow,
    byService,
    hour
  ]);
  if (!board || !whole) {
    return (
      <div data-wide="" className="flex flex-col gap-6">
        <Pending queries={[read]} />
      </div>
    );
  }

  const at = (changes: Record<string, string | number | undefined>) =>
    pathWith(path, query, changes, "everything");
  const filtered = Object.keys(board.filters).filter(
    (k) => k !== "view" && k !== "state"
  );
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

  // The board's "Requests, 24h" column, from each service's requests; left out
  // while history is unavailable or the read failed.
  let requests: ServiceRequests | null = null;
  if (byService.data) {
    const lines = byService.data.series;
    requests = {
      byService: new Map(
        lines
          .filter((l) => l.group && l.group !== "other")
          .map((l) => [
            l.group as string,
            {
              points: l.points.map(([t, v]) => [t ?? null, v ?? null]),
              rate: averageRate(l.points, byService.data)
            }
          ])
      ),
      complete: !lines.some((l) => l.group === "other")
    };
  } else if (byService.isFetching) {
    requests = { byService: new Map(), complete: false };
  }
  // Each server's CPU now: its newest figure from the last few steps, so a
  // silent server has none. Past the top ten the API folds servers into
  // "other", so the list is then incomplete.
  let cpu: ServerCpu | null = null;
  if (cpuNow.data) {
    const lines = cpuNow.data.series;
    cpu = {
      byServer: new Map(
        lines
          .filter((l) => l.group && l.group !== "other")
          .map((l) => [
            l.group as string,
            last(values({ ...l, points: l.points.slice(-3) }))
          ])
      ),
      complete: !lines.some((l) => l.group === "other")
    };
  } else if (cpuNow.isFetching) {
    cpu = { byServer: new Map(), complete: false };
  }

  const total = Object.values(board.summary).reduce((a, b) => a + b, 0);
  const inSync = board.summary.in_sync ?? 0;
  const look = total - inSync - (board.summary.unknown ?? 0);
  const noun = board.view === "services" ? "service" : "server";
  const note = board.state
    ? `Showing ${pluralize(board.rows, noun)} with ${/^[aeiou]/i.test(LABELS[board.state] ?? "") ? "an" : "a"} ${(LABELS[board.state] ?? board.state).toLowerCase()} cell`
    : filtered.length
      ? `Showing ${pluralize(board.rows, noun)}`
      : `Showing every ${noun}`;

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
            <span className="ms-auto inline-flex items-center gap-2 text-xs text-ink-muted">
              <span
                className="h-3 w-0 border-s border-dashed border-info"
                aria-hidden="true"
              />
              Deploys marked on every chart
            </span>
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

      <section
        className="min-w-0 rounded-card border border-line bg-canvas"
        aria-labelledby="everything"
      >
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
          <div className="flex flex-col gap-0.5">
            <h2 id="everything" className="text-sm font-semibold">
              Every service on every server
            </h2>
            <span className="text-xs text-ink-muted">
              {pluralize(total, "placement")} · {inSync} in sync · {look} need
              {look === 1 ? "s" : ""} a look
            </span>
          </div>
          <Segmented as="nav" aria-label="Rows">
            <Link
              className={segmentClass()}
              href={at({ view: "services", page: undefined })}
              aria-current={board.view === "services" ? "true" : undefined}
            >
              Services × servers
            </Link>
            <Link
              className={segmentClass()}
              href={at({ view: "servers", page: undefined })}
              aria-current={board.view === "servers" ? "true" : undefined}
            >
              Servers × services
            </Link>
          </Segmented>
        </div>

        <StateChips
          board={board}
          href={(state) => at({ state, page: undefined })}
          note={note}
        />

        <div className="border-b border-line px-4 py-2.5">
          <Disclosure summary="Filters" open={filtered.length > 0}>
            <Filters onSubmit={(e) => e.preventDefault()}>
              <TextFilter
                id="q"
                label="Service"
                value={query.q ?? ""}
                placeholder="Name"
                onChange={(q) => filter({ q })}
              />
              <SelectFilter
                id="project"
                label="Project"
                value={query.project ?? ""}
                options={board.projects.map((p) => ({
                  value: String(p.id),
                  label: p.name
                }))}
                onChange={(project) => filter({ project })}
              />
              {LABEL_KEYS.map((key) => (
                <SelectFilter
                  key={key}
                  id={key}
                  label={sentenceCase(key)}
                  value={query[key] ?? ""}
                  options={(board.label_values[key] ?? []).map((v) => ({
                    value: v,
                    label: v
                  }))}
                  onChange={(value) => filter({ [key]: value })}
                />
              ))}
              <SelectFilter
                id="group"
                label="Group by"
                value={query.group ?? ""}
                all="Automatic"
                options={[
                  { value: "none", label: "Nothing" },
                  ...LABEL_KEYS.map((key) => ({
                    value: key,
                    label: sentenceCase(key)
                  }))
                ]}
                onChange={(group) => filter({ group })}
              />
              {Object.keys(board.filters).some((k) => k !== "view") && (
                <ButtonLink
                  href={pathWith(
                    path,
                    {},
                    { view: board.view, range: query.range },
                    "everything"
                  )}
                  variant="plain"
                >
                  Clear
                </ButtonLink>
              )}
            </Filters>
          </Disclosure>
        </div>

        {board.groups.length === 0 ? (
          <div className="p-4">
            <EmptyState
              title={
                board.projects.length === 0
                  ? "Nothing to show yet"
                  : "Nothing matches these filters"
              }
              icon="board"
              action={
                board.projects.length === 0 ? (
                  <ButtonLink href="/projects/new">Create a project</ButtonLink>
                ) : (
                  <ButtonLink
                    href={pathWith(
                      path,
                      {},
                      { view: board.view, range: query.range }
                    )}
                  >
                    Clear filters
                  </ButtonLink>
                )
              }
            />
          </div>
        ) : (
          <Matrix
            board={board}
            requests={requests}
            cpu={board.view === "servers" ? cpu : null}
          />
        )}

        {board.pages > 1 && (
          <div className="border-t border-line px-4 py-3">
            <Pagination
              label={`Page ${board.page} of ${board.pages}`}
              previous={
                board.page > 1 ? at({ page: board.page - 1 }) : undefined
              }
              next={
                board.page < board.pages
                  ? at({ page: board.page + 1 })
                  : undefined
              }
            />
          </div>
        )}

        <CellKey />
      </section>
    </div>
  );
};
