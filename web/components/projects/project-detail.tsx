"use client";

import { useQueries, useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { deleteProject } from "@/app/(shell)/projects/changes";
import { AutoRefresh } from "@/components/auto-refresh";
import { Chart } from "@/components/charts/chart";
import { formatValue, RANGE_NOTE } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { Sparkline } from "@/components/charts/sparkline";
import { ChartGrid, StatGrid, StatTile } from "@/components/charts/stat-tile";
import { ConfirmButton } from "@/components/confirm-button";
import { useCrumbs } from "@/components/crumbs";
import { DeploymentStatus } from "@/components/deployment-status";
import { Icon } from "@/components/icon";
import { EmptyState, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import {
  averagePerMinute,
  avgNote,
  nowOf,
  windowOf
} from "@/components/service/window";
import { ButtonLink } from "@/components/ui/button";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { useAction } from "@/lib/api/action";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { pluralize } from "@/lib/text";
import {
  change,
  type HistoryLine,
  healthOf,
  type ServiceSummary,
  shortDate,
  tileOf
} from "./data";
import { Dot, HealthBadge, PageHead, ProjectTabs, Tile } from "./parts";

type Deployment = components["schemas"]["Deployment"];
type Cell = components["schemas"]["BoardCell"];

const eventTone = (action: string) =>
  action.includes("fail") || action.includes("delet")
    ? "bad"
    : action.includes("deploy")
      ? "info"
      : "mute";

// A project: its services with what each is doing, and its charts.
export const ProjectDetail = () => {
  const id = useIdParam();
  const read = useQuery(queries.project(id));
  const project = read.data;
  useCrumbs([
    { label: "Projects", href: "/projects" },
    { label: project?.name ?? "Project", href: `/projects/${id}` }
  ]);
  const [range, setRange] = useRange("24h");
  const summary = useQuery(
    queries.historySummary({ scope: "project", id, range })
  );
  const series = useQuery(
    queries.historySeries({
      scope: "project",
      id,
      metrics: "cpu,memory,requests",
      range,
      by: "service"
    })
  );
  const board = useQuery(queries.board({ project: id }));
  const events = useQuery(queries.projectEvents(id));
  const services = project?.services ?? [];
  const deploys = useQueries({
    queries: services.map((s) => queries.deployments(s.id))
  });

  // Meridian removes the services from their nodes.
  const remove = useAction({
    run: () => deleteProject(id),
    done: () => ({
      notice: "Project deleted, with its services.",
      to: "/projects"
    }),
    alert: true
  });
  if (!project) return <Pending queries={[read]} />;

  const health = healthOf(services);
  const apps = board.data?.apps.filter((a) => a.project_id === id) ?? [];
  const appOf = (s: ServiceSummary) => apps.find((a) => a.name === s.name);
  const cells = board.data?.groups.flatMap((g) => g.cells) ?? [];
  const serverName = (sid: number) =>
    board.data?.servers.find((s) => s.id === sid);
  const cellsOf = (s: ServiceSummary): Cell[] => {
    const app = appOf(s);
    return app ? cells.filter((c) => c.app_id === app.id) : [];
  };
  const serverIds = [
    ...new Set(
      services.flatMap((s) =>
        cellsOf(s)
          .filter((c) => c.state !== "missing")
          .map((c) => c.server_id)
      )
    )
  ];
  const domains = new Set(
    services.flatMap((s) => (s.domain ? [s.domain] : []))
  );
  const busy = services.filter(
    (s) =>
      s.status === "queued" ||
      s.status === "building" ||
      s.status === "deploying"
  ).length;
  const active = services.filter((s) => s.status === "active").length;
  const drifted = services.filter((s) =>
    cellsOf(s).some((c) => c.state === "drifted")
  );

  const lines = series.data?.series ?? [];
  const lineOf = (metric: string, service: number) =>
    lines.find((l) => l.metric === metric && l.group === String(service));
  const byMetric = (metric: string) => lines.filter((l) => l.metric === metric);
  // A metric now, all services: only the project's services as they are
  // (not a deleted one's line), each at its newest complete step.
  const live = new Set(services.map((s) => String(s.id)));
  const nowTotal = (metric: string) => {
    const step = series.data?.step;
    if (step == null) return null;
    let sum: number | null = null;
    for (const l of byMetric(metric)) {
      if (!l.group || !live.has(l.group)) continue;
      const v = nowOf(l.points, step);
      if (v != null) sum = (sum ?? 0) + v;
    }
    return sum;
  };

  const activity = (events.data?.events ?? []).slice(0, 6);

  return (
    <div className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHead
        title={project.name}
        lead={<Tile icon="projects" />}
        badge={
          services.length > 0 && health.tone !== "ok" ? (
            <HealthBadge health={health} />
          ) : undefined
        }
        meta={
          <>
            <span>
              {pluralize(services.length, "service")} · created{" "}
              {shortDate(project.created_at)}
            </span>
            {serverIds.length > 0 && (
              <span>
                on{" "}
                {serverIds.map((sid, i) => (
                  <span key={sid}>
                    {i > 0 && ", "}
                    <Link href={`/servers/${sid}`}>
                      {serverName(sid)?.short_name ?? `server ${sid}`}
                    </Link>
                  </span>
                ))}
              </span>
            )}
            {domains.size > 0 && (
              <span>{pluralize(domains.size, "domain")}</span>
            )}
          </>
        }
      >
        <ButtonLink href={`/projects/${project.id}/new`} variant="primary">
          <Icon name="plus" /> Add service
        </ButtonLink>
      </PageHead>

      <ProjectTabs id={id} current="services" count={services.length} />

      <div className="flex flex-wrap items-center gap-3">
        <RangePicker value={range} onChange={setRange} />
        <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
        <span className="ms-auto inline-flex items-center gap-2 text-xs text-ink-muted">
          <Dot tone="accent" />
          Deploys marked on every chart
        </span>
      </div>

      <HistoryState query={summary}>
        {(data) => {
          const requests = tileOf(data, "requests");
          const errors = tileOf(data, "error_rate");
          const p95 = tileOf(data, "p95");
          const cpu = tileOf(data, "cpu");
          const memory = tileOf(data, "memory");
          const egress = tileOf(data, "egress");
          const against = `vs. previous ${range}`;
          const window = windowOf(range, data);
          // CPU and memory are means over the range; the cards and charts
          // below read now.
          const avg = `avg over the ${window.label}`;
          return (
            <StatGrid label="Project summary">
              <StatTile
                label="Requests"
                value={formatValue(
                  averagePerMinute(requests?.value, window),
                  "per_min"
                )}
                delta={change(requests, "up")}
                spark={requests?.spark ?? []}
                note={avgNote(requests?.value, window)}
              />
              <StatTile
                label="Error rate"
                value={formatValue(errors?.value, "percent")}
                delta={change(errors, "down")}
                spark={errors?.spark ?? []}
                tone="bad"
                note={`5xx, ${against}`}
              />
              <StatTile
                label="p95 latency"
                value={formatValue(p95?.value, "ms")}
                delta={change(p95, "down")}
                spark={p95?.spark ?? []}
                tone="2"
                note={against}
              />
              <StatTile
                label="CPU"
                value={formatValue(cpu?.value, "cores")}
                delta={change(cpu, "none")}
                spark={cpu?.spark ?? []}
                note={
                  serverIds.length > 0
                    ? `${avg}, across ${pluralize(serverIds.length, "server")}`
                    : `${avg}, ${against}`
                }
              />
              <StatTile
                label="Memory"
                value={formatValue(memory?.value, "bytes")}
                delta={change(memory, "none")}
                spark={memory?.spark ?? []}
                tone="3"
                note={`${avg}, ${against}`}
              />
              <StatTile
                label="Egress"
                value={formatValue(egress?.value, "bytes")}
                delta={change(egress, "none")}
                spark={egress?.spark ?? []}
                tone="2"
                note={`sent to clients, ${against}`}
              />
            </StatGrid>
          );
        }}
      </HistoryState>

      <section className="flex flex-col gap-3" aria-labelledby="services-h">
        <div className="flex flex-wrap items-baseline gap-2.5">
          <h2 id="services-h" className="text-sm font-semibold">
            Services
          </h2>
          <span className="text-xs text-ink-muted">
            {[
              active > 0 && `${active} active`,
              busy > 0 && `${busy} deploying`,
              drifted.length > 0 &&
                `${drifted.map((s) => s.name).join(", ")} drifted`
            ]
              .filter(Boolean)
              .join(" · ")}
          </span>
        </div>
        {services.length === 0 ? (
          <EmptyState title="No services yet" icon="apps">
            Add one from a GitHub repo, which Meridian builds, or from an image.
          </EmptyState>
        ) : (
          <div className="grid grid-cols-[repeat(auto-fit,minmax(min(400px,100%),1fr))] gap-4">
            {services.map((s, i) => (
              <ServiceCard
                key={s.id}
                service={s}
                latest={deploys[i]?.data?.deployments[0]}
                cells={cellsOf(s)}
                servers={board.data?.servers ?? []}
                spark={{
                  cpu: lineOf("cpu", s.id),
                  memory: lineOf("memory", s.id),
                  requests: lineOf("requests", s.id)
                }}
                history={series}
                step={series.data?.step}
                quiet={historyCode(summary.error) !== null}
                range={range}
              />
            ))}
          </div>
        )}
      </section>

      {services.length > 0 && historyCode(summary.error) === null && (
        <ChartGrid label="Project charts">
          <HistoryState query={series}>
            {(data) => (
              <>
                <Chart
                  title="Requests by service"
                  value={formatValue(nowTotal("requests"), "req/min")}
                  sub="now, all services"
                  kind="line"
                  unit="req/min"
                  series={byMetric("requests")}
                  deploys={data.deploys}
                  range={range}
                  from={data.from}
                  to={data.to}
                />
                <Chart
                  title="Memory by service"
                  value={formatValue(nowTotal("memory"), "bytes")}
                  sub="now, all services"
                  kind="area"
                  unit="bytes"
                  series={byMetric("memory")}
                  deploys={data.deploys}
                  range={range}
                  from={data.from}
                  to={data.to}
                />
              </>
            )}
          </HistoryState>
        </ChartGrid>
      )}

      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(420px,100%),1fr))] items-start gap-4">
        <Card>
          <CardHeader>
            <span>Recent activity</span>
            <Link href="/events" className="text-xs font-normal">
              All activity
            </Link>
          </CardHeader>
          {activity.length === 0 ? (
            <p className="p-4 text-sm text-ink-muted">
              Nothing has happened in this project lately.
            </p>
          ) : (
            <ul>
              {activity.map((e) => (
                <li
                  key={e.id}
                  className="flex items-center gap-3 border-b border-line px-4 py-2.5 text-sm last:border-b-0"
                >
                  <Dot tone={eventTone(e.action)} />
                  <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <span className="truncate">{e.summary}</span>
                    <span className="text-xs text-ink-muted">
                      {e.actor_name}
                    </span>
                  </div>
                  <span className="text-xs whitespace-nowrap text-ink-muted">
                    <TimeAgo time={e.created_at} />
                  </span>
                </li>
              ))}
            </ul>
          )}
        </Card>

        <Card className="border-bad/30">
          <CardHeader>
            <span className="text-bad">Danger zone</span>
          </CardHeader>
          <CardBody>
            <div className="flex flex-col gap-1">
              <span className="font-medium">Delete project</span>
              <p className="text-xs text-ink-muted">
                Stops its {pluralize(services.length, "service")} and removes
                their containers from their nodes. Deploy history and variables
                go too.
              </p>
            </div>
            <div>
              <ConfirmButton
                message={`Delete ${project.name} and its ${pluralize(services.length, "service")}? Meridian removes them from their nodes.`}
                variant="danger"
                disabled={remove.isPending || remove.isSuccess}
                onConfirm={() => remove.mutate()}
              >
                Delete project
              </ConfirmButton>
            </div>
          </CardBody>
        </Card>
      </div>
    </div>
  );
};

const ServiceCard = ({
  service,
  latest,
  cells,
  servers,
  spark,
  history,
  step,
  quiet,
  range
}: {
  service: ServiceSummary;
  latest: Deployment | undefined;
  cells: Cell[];
  servers: components["schemas"]["BoardServer"][];
  spark: Record<"cpu" | "memory" | "requests", HistoryLine | undefined>;
  history: Parameters<typeof HistoryState>[0]["query"];
  // The series' step, seconds: "now" is the newest complete one.
  step: number | undefined;
  // The page says once that history is off; a card stays quiet.
  quiet: boolean;
  range: string;
}) => {
  const src = service.source;
  const drift = cells.filter((c) => c.state === "drifted");
  const name = (id: number) => servers.find((s) => s.id === id)?.short_name;
  const runsOn = cells.filter((c) => c.state !== "missing");
  const deploying =
    service.status === "building" ||
    service.status === "deploying" ||
    service.status === "queued";
  const tone =
    latest?.status === "active"
      ? "ok"
      : latest?.status === "failed"
        ? "bad"
        : latest && deploying
          ? "info"
          : "mute";
  return (
    <article className="flex flex-col rounded-tile border border-line bg-canvas">
      <div className="flex flex-1 flex-col gap-3 p-4">
        <div className="flex items-start gap-2.5">
          <Tile
            icon={src.kind === "image" ? "image" : "repo"}
            label={src.kind === "image" ? "Docker image" : "GitHub repository"}
          />
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <Link
              href={`/services/${service.id}`}
              className="truncate text-sm font-semibold"
            >
              {service.name}
            </Link>
            <span className="truncate font-mono text-xs text-ink-muted">
              {src.kind === "image"
                ? src.image
                : `${src.repo} · ${src.branch}${src.root_dir && src.root_dir !== "/" ? ` · ${src.root_dir}` : ""}`}
            </span>
          </div>
          <DeploymentStatus status={service.status} />
        </div>

        {deploying && latest && (
          <p className="flex flex-wrap items-center justify-between gap-2 text-xs text-ink-muted">
            <span>
              {latest.status === "queued" ? "Queued" : "Building"} deploy #
              {latest.id}
            </span>
            <Link href={`/deployments/${latest.id}`}>Build log</Link>
          </p>
        )}

        {drift.length > 0 && (
          <p className="flex items-center gap-1.5 text-xs text-warn">
            <Icon name="warn" className="size-3.5 shrink-0" />
            <span>
              Drifted on{" "}
              {drift.map((c) => name(c.server_id) ?? c.server_id).join(", ")}
              {drift[0]?.version && (
                <>
                  : runs <code>{drift[0].version.slice(0, 7)}</code>
                  {drift[0].release && (
                    <>
                      , should run <code>{drift[0].release.slice(0, 7)}</code>
                    </>
                  )}
                </>
              )}
            </span>
          </p>
        )}

        <Facts className="text-xs">
          <dt>Domain</dt>
          <dd>
            {service.domain ? (
              <a href={`https://${service.domain}`} className="font-mono">
                {service.domain}
              </a>
            ) : (
              <span className="text-ink-faint">None yet</span>
            )}
          </dd>
          <dt>Runs on</dt>
          <dd>
            {runsOn.length === 0 ? (
              <span className="text-ink-faint">Nowhere yet</span>
            ) : (
              runsOn.map((c) => (
                <Link
                  key={c.server_id}
                  href={`/servers/${c.server_id}`}
                  className="me-2"
                >
                  {name(c.server_id) ?? `server ${c.server_id}`}
                </Link>
              ))
            )}
          </dd>
        </Facts>

        <div className={cx("mt-auto", quiet && "hidden")}>
          <HistoryState query={history}>
            {() => (
              <div className="flex flex-col gap-1.5">
                <span className="text-xs text-ink-faint">
                  Now, and the last {range}
                </span>
                <div className="grid grid-cols-3 gap-3">
                  {(
                    [
                      ["CPU", spark.cpu, "1", "cores"],
                      ["Memory", spark.memory, "3", "bytes"],
                      ["Requests", spark.requests, "2", "req/min"]
                    ] as const
                  ).map(([label, line, tone, unit]) => {
                    const now =
                      line && step != null ? nowOf(line.points, step) : null;
                    return (
                      <div
                        key={label}
                        className="flex min-w-0 flex-col gap-0.5"
                      >
                        <div className="flex justify-between gap-1.5 text-xs text-ink-muted">
                          <span>{label}</span>
                          <span className="font-medium text-ink">
                            {line
                              ? formatValue(now, unit)
                              : label === "Requests"
                                ? "no HTTP"
                                : "—"}
                          </span>
                        </div>
                        <Sparkline
                          points={line?.points ?? []}
                          tone={line ? tone : "line"}
                          className="block h-7 w-full"
                          label={`${service.name} ${label.toLowerCase()} over ${range}${line ? `, now ${formatValue(now, unit)}` : ""}`}
                        />
                      </div>
                    );
                  })}
                </div>
              </div>
            )}
          </HistoryState>
        </div>
      </div>
      <div className="flex items-center gap-2 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
        {latest ? (
          <>
            <Dot tone={tone} />
            <span className="min-w-0 truncate">
              <Link
                href={`/deployments/${latest.id}`}
                className="font-medium text-ink"
              >
                #{latest.id}
              </Link>
              {latest.commit_sha && (
                <>
                  {" · "}
                  <code>{latest.commit_sha.slice(0, 7)}</code>{" "}
                  {latest.commit_message.split("\n")[0]}
                </>
              )}
              {!latest.commit_sha && latest.image && <> · {latest.image}</>}
              {" · "}
              <TimeAgo time={latest.created_at} />
            </span>
          </>
        ) : (
          <span>No deploys yet</span>
        )}
      </div>
    </article>
  );
};
