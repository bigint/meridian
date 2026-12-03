"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { AutoRefresh } from "@/components/auto-refresh";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { formatValue, toneAt } from "@/components/charts/format";
import {
  HistoryOff,
  HistoryState,
  HistoryUnavailable,
  historyCode
} from "@/components/charts/history-state";
import { Meter } from "@/components/charts/meter";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { Sparkline } from "@/components/charts/sparkline";
import { Legend, StackBar } from "@/components/charts/stack-bar";
import { ChartGrid, StatGrid, StatTile } from "@/components/charts/stat-tile";
import { useCrumbs } from "@/components/crumbs";
import { Labels, Place } from "@/components/fleet";
import { Icon } from "@/components/icon";
import { Badge, PageHeader, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import { Dot } from "@/components/servers/dot";
import {
  change,
  type Host,
  hostNow,
  type Line,
  lineOf,
  shortNames
} from "@/components/servers/stats";
import { Button, ButtonLink } from "@/components/ui/button";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Filters } from "@/components/ui/field";
import { EmptyRow, Table } from "@/components/ui/table";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";

const FLEET = "fleet" as const;

// How many servers a history split by server keeps.
const TOP_SERVERS = 10;

const CAPPED = "Only the 10 busiest servers have figures";

// Servers: every one that joined or reports, with what each is doing now.
export const ServersView = () => {
  useCrumbs([{ label: "Servers", href: "/servers" }]);
  const router = useRouter();
  const search = useSearchParams();
  const q = (search.get("q") ?? "").trim().toLowerCase();
  const region = search.get("region") ?? "";
  const provider = search.get("provider") ?? "";
  const role = search.get("role") ?? "";
  const silentOnly = search.get("silent") === "1";
  const [range, setRange] = useRange();

  const list = useQuery(queries.servers({}));
  const servers = list.data?.servers ?? [];
  const now = useQuery({
    ...queries.historySeries({
      scope: FLEET,
      metrics: "cpu_percent,cpu,memory_percent,memory,load1,disk_used",
      by: "server",
      range: "1h"
    })
  });
  // Fleet sums come from the fleet itself, never from adding up the (at
  // most 10) servers the split keeps.
  const fleetNow = useQuery(
    queries.historySeries({
      scope: FLEET,
      metrics: "cpu_percent,cpu,memory_percent,memory,disk_used",
      range: "1h"
    })
  );
  const trend = useQuery(
    queries.historySeries({
      scope: FLEET,
      metrics: "cpu_percent,memory_percent",
      by: "server",
      range
    })
  );
  const total = useQuery(
    queries.historySeries({ scope: FLEET, metrics: "disk_used", range })
  );
  const summary = useQuery(queries.historySummary({ scope: FLEET, range }));

  if (!list.data) return <Pending queries={[list]} />;

  const names = shortNames(servers);
  const running = (id: number) =>
    servers.find((s) => s.id === id)?.running ?? 0;

  const silent = servers.filter((s) => s.stale);
  const reporting = servers.filter((s) => s.reporting && !s.stale);
  const versions = new Map<string, number>();
  for (const s of servers) {
    if (s.agent_version) {
      versions.set(s.agent_version, (versions.get(s.agent_version) ?? 0) + 1);
    }
  }
  const newest = [...versions.keys()].sort(compareVersions).at(-1) ?? null;
  const behind = servers.filter(
    (s) => s.agent_version && newest && s.agent_version !== newest
  );

  const labelValues = (key: string) =>
    [
      ...new Set(
        servers.map((s) => s.labels[key]).filter((v): v is string => !!v)
      )
    ].sort();
  const regions = labelValues("region");
  const providers = labelValues("provider");
  const rolesAll = [...new Set(servers.flatMap((s) => s.roles))].sort();

  const shown = servers.filter((s) => {
    const roles = s.roles;
    const hay = [
      s.name,
      s.hostname,
      ...Object.entries(s.labels).map(([k, v]) => `${k}=${v}`)
    ]
      .join(" ")
      .toLowerCase();
    return (
      (!q || hay.includes(q)) &&
      (!region || s.labels.region === region) &&
      (!provider || s.labels.provider === provider) &&
      (!role || roles.includes(role)) &&
      (!silentOnly || s.stale)
    );
  });

  const setParam = (key: string, value: string) => {
    const next = new URLSearchParams(search.toString());
    if (value) next.set(key, value);
    else next.delete(key);
    const text = next.toString();
    router.replace(text ? `/servers?${text}` : "/servers", { scroll: false });
  };

  // The fleet as the last hour says it.
  const fleet = hostNow(fleetNow.data);
  const coresUsed = fleet.coresUsed;
  const coresTotal = fleet.cores;
  const memUsed = fleet.memory;
  const memTotal = fleet.memoryTotal;
  const diskUsed = fleet.disk;
  // by=server keeps the 10 busiest servers; the rest have no line.
  const capped = Boolean(now.data) && servers.length > TOP_SERVERS;
  const noFigure = (id: number) =>
    capped && !lineOf(now.data, "cpu_percent", id);

  const containers = servers.reduce((n, s) => n + running(s.id), 0);
  const nodesWithContainers = servers.filter((s) => running(s.id) > 0).length;

  const tile = (key: string) => summary.data?.tiles.find((t) => t.key === key);
  const cpuTile = tile("cpu");
  const memTile = tile("memory");
  const diskLine = total.data?.series[0];
  const summaryOk = Boolean(summary.data);

  // The three busiest servers' lines, named as the list names them.
  const busiest = (metric: string): ChartSeries[] =>
    (trend.data?.series ?? [])
      .filter((l: Line) => l.metric === metric && l.group !== "other")
      .slice(0, 3)
      .map((l: Line) => ({ ...l, label: names.get(l.group ?? "") ?? l.label }));

  const attention = [
    ...silent.map((s) => ({
      key: `silent-${s.id}`,
      badge: "Silent",
      tone: "warn" as const,
      title: (
        <>
          <Link href={`/servers/${s.id}`}>{s.short_name}</Link> has not reported
          for <TimeAgo time={s.last_seen_at} />
        </>
      ),
      meta: "Check the agent with systemctl status meridian-agent."
    })),
    ...behind.map((s) => ({
      key: `behind-${s.id}`,
      badge: "Behind",
      tone: "warn" as const,
      title: (
        <>
          <Link href={`/servers/${s.id}`}>{s.short_name}</Link> runs agent{" "}
          {s.agent_version}; the newest seen is {newest}
        </>
      ),
      meta: "It updates itself on its next report."
    })),
    ...servers.flatMap((s) => {
      const strays = s.stray;
      return strays > 0
        ? [
            {
              key: `stray-${s.id}`,
              badge: "Stray",
              tone: "info" as const,
              title: (
                <>
                  <Link href={`/servers/${s.id}`}>{s.short_name}</Link> runs{" "}
                  {strays} {strays === 1 ? "service" : "services"} Meridian did
                  not place
                </>
              ),
              meta: "Remove it or leave it be."
            }
          ]
        : [];
    })
  ];

  const byRegion = regions.map((name, i) => {
    const members = servers.filter((s) => s.labels.region === name);
    const ids = members.map((s) => s.id);
    const h = members.map((s) => hostNow(now.data, s.id));
    // A sum over every member, or nothing: a missing one would understate it.
    const part = (pick: (x: Host) => number | null) => {
      const v = h.map(pick);
      return v.length > 0 && v.every((x) => x != null)
        ? (v as number[]).reduce((a, b) => a + b, 0)
        : null;
    };
    const cores = part((x) => x.cores);
    const used = cores != null ? part((x) => x.coresUsed) : null;
    const first = members[0];
    return {
      name,
      tone: i,
      where: [first?.labels.city, first?.labels.provider]
        .filter(Boolean)
        .join(" · "),
      members,
      containers: ids.reduce((n, id) => n + running(id), 0),
      cpuShare: cores && used != null ? (used / cores) * 100 : null,
      memUsed: part((x) => x.memory),
      memTotal: part((x) => x.memoryTotal),
      silent: members.some((s) => s.stale)
    };
  });

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title="Servers"
        meta={
          <>
            {silent.length > 0 && (
              <>
                <Badge tone="warn">
                  <Icon name="warn" />
                  {silent.length} silent
                </Badge>{" "}
              </>
            )}
            {servers.length} {servers.length === 1 ? "server" : "servers"}
            {regions.length > 0 &&
              ` in ${regions.length} ${regions.length === 1 ? "region" : "regions"}`}
            {providers.length > 0 &&
              ` on ${providers.length} ${providers.length === 1 ? "provider" : "providers"}`}
            . A server that stops reporting is marked silent.
          </>
        }
      >
        <ButtonLink href="/agents">Agents</ButtonLink>
        <ButtonLink href="/servers/add" variant="primary">
          <Icon name="plus" />
          Add server
        </ButtonLink>
      </PageHeader>

      <StatGrid label="Fleet summary">
        <StatTile
          label="Servers reporting"
          value={
            <>
              {reporting.length}{" "}
              <span className="text-xs font-normal text-ink-muted">
                of {servers.length}
              </span>
            </>
          }
          delta={
            silent.length > 0
              ? { text: `${silent.length} silent`, tone: "bad" }
              : undefined
          }
          note={
            silent[0]
              ? `${silent[0].short_name} quiet since last report`
              : "Every server is reporting"
          }
        />
        {summaryOk && (
          <>
            <StatTile
              label="CPU cores used"
              value={
                <>
                  {coresUsed != null ? coresUsed.toFixed(1) : "—"}{" "}
                  {coresTotal != null && (
                    <span className="text-xs font-normal text-ink-muted">
                      of ≈{coresTotal}
                    </span>
                  )}
                </>
              }
              delta={change(
                cpuTile?.value ?? null,
                cpuTile?.previous ?? null,
                "cores"
              )}
              spark={cpuTile?.spark}
              note="Now; the change is the range's average against the one before"
            />
            <StatTile
              label="Memory"
              value={
                <>
                  {memUsed != null ? formatValue(memUsed, "bytes") : "—"}{" "}
                  {memTotal != null && (
                    <span className="text-xs font-normal text-ink-muted">
                      of ≈{formatValue(memTotal, "bytes")}
                    </span>
                  )}
                </>
              }
              delta={change(
                memTile?.value ?? null,
                memTile?.previous ?? null,
                "bytes"
              )}
              spark={memTile?.spark}
              tone="3"
              note={
                memUsed != null && memTotal
                  ? `${Math.round((memUsed / memTotal) * 100)}% of the fleet's memory`
                  : undefined
              }
            />
          </>
        )}
        {now.data && (
          <StatTile
            label="Disk"
            value={diskUsed != null ? formatValue(diskUsed, "bytes") : "—"}
            spark={diskLine?.points}
            tone="warn"
            note="Used across the fleet"
          />
        )}
        <StatTile
          label="Containers"
          value={
            <>
              {containers}{" "}
              <span className="text-xs font-normal text-ink-muted">
                on {nodesWithContainers}{" "}
                {nodesWithContainers === 1 ? "node" : "nodes"}
              </span>
            </>
          }
          tone="2"
          note="Running, as the agents last reported"
        />
        <StatTile
          label="Agent versions"
          value={newest ?? "—"}
          delta={
            behind.length > 0
              ? { text: `${behind.length} behind`, tone: "bad" }
              : undefined
          }
          note={
            newest
              ? `${versions.get(newest)} of ${servers.length} on the newest`
              : "No agent has reported"
          }
        />
      </StatGrid>

      <section className="flex flex-col gap-3" aria-label="Fleet charts">
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-sm font-semibold">Fleet load</h2>
          <RangePicker value={range} onChange={setRange} />
          <span className="text-xs text-ink-muted">
            The three busiest servers
          </span>
        </div>
        <HistoryState query={trend}>
          <ChartGrid label="Fleet load charts">
            <Chart
              title="CPU by server"
              value={
                coresUsed != null && coresTotal
                  ? `${formatValue((coresUsed / coresTotal) * 100, "percent")} now`
                  : undefined
              }
              sub={
                coresUsed != null && coresTotal
                  ? `${coresUsed.toFixed(1)} of ≈${coresTotal} cores busy`
                  : undefined
              }
              kind="line"
              unit="percent"
              max={100}
              series={busiest("cpu_percent")}
              deploys={trend.data?.deploys}
              range={range}
              from={trend.data?.from}
              to={trend.data?.to}
            />
            <Chart
              title="Memory by server"
              value={
                memUsed != null
                  ? `${formatValue(memUsed, "bytes")} used`
                  : undefined
              }
              sub={
                memTotal != null
                  ? `of ≈${formatValue(memTotal, "bytes")}`
                  : undefined
              }
              kind="line"
              unit="percent"
              max={100}
              series={busiest("memory_percent")}
              deploys={trend.data?.deploys}
              range={range}
              from={trend.data?.from}
              to={trend.data?.to}
            />
          </ChartGrid>
        </HistoryState>
      </section>

      <Card as="section" aria-label="All servers">
        <CardHeader>
          <Filters
            align="center"
            onSubmit={(e) => {
              e.preventDefault();
              const input = e.currentTarget.elements.namedItem("q");
              if (input instanceof HTMLInputElement)
                setParam("q", input.value.trim());
            }}
          >
            <label htmlFor="q" className="sr-only">
              Search servers
            </label>
            <input
              type="search"
              id="q"
              name="q"
              key={q}
              defaultValue={search.get("q") ?? ""}
              placeholder="Name, hostname or label"
            />
            <Pick
              label="Region"
              all="All regions"
              value={region}
              options={regions}
              onChange={(v) => setParam("region", v)}
            />
            {providers.length > 0 && (
              <Pick
                label="Provider"
                all="All providers"
                value={provider}
                options={providers}
                onChange={(v) => setParam("provider", v)}
              />
            )}
            {rolesAll.length > 0 && (
              <Pick
                label="Role"
                all="All roles"
                value={role}
                options={rolesAll}
                onChange={(v) => setParam("role", v)}
              />
            )}
            <Button
              type="button"
              pressed={silentOnly}
              onClick={() => setParam("silent", silentOnly ? "" : "1")}
            >
              Only silent <span className="font-mono">{silent.length}</span>
            </Button>
          </Filters>
          <span className="text-xs font-normal text-ink-muted">
            {shown.length === servers.length
              ? `Showing ${servers.length} ${servers.length === 1 ? "server" : "servers"}`
              : `Showing ${shown.length} of ${servers.length} servers`}
          </span>
        </CardHeader>
        <div className="relative overflow-x-auto">
          <Table>
            <thead>
              <tr>
                <th scope="col">Server</th>
                <th scope="col">Place</th>
                <th scope="col">Roles and labels</th>
                <th scope="col" className="text-end">
                  Containers
                </th>
                <th scope="col">CPU</th>
                <th scope="col">Memory</th>
                <th scope="col">Disk</th>
                <th scope="col" className="text-end">
                  Load 1m
                </th>
                <th scope="col">Agent</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((s) => {
                const h = hostNow(now.data, s.id);
                const dim = s.stale ? "opacity-55" : undefined;
                return (
                  <tr key={s.id} className={cx(s.stale && "bg-warn-soft")}>
                    <th scope="row">
                      <div className="flex items-center gap-2.5">
                        <Dot
                          tone={s.stale ? "warn" : s.reporting ? "ok" : "mute"}
                        />
                        <div className="flex min-w-0 flex-col">
                          <Link href={`/servers/${s.id}`}>{s.short_name}</Link>
                          {s.hostname !== s.short_name && (
                            <span className="font-mono text-2xs font-normal whitespace-nowrap text-ink-muted">
                              {s.hostname}
                            </span>
                          )}
                        </div>
                      </div>
                    </th>
                    <td className="whitespace-nowrap">
                      <Place server={s} />
                      {s.labels.provider && (
                        <div className="text-xs text-ink-muted">
                          {s.labels.provider}
                        </div>
                      )}
                    </td>
                    <td>
                      <div className="flex max-w-52 flex-wrap gap-1">
                        {s.roles.map((r) => (
                          <Badge key={r}>{r}</Badge>
                        ))}
                        <Labels labels={s.labels} />
                      </div>
                    </td>
                    <td className="text-end">{running(s.id)}</td>
                    <td className={dim}>
                      {h.cpuPercent != null ? (
                        <>
                          <div className="flex min-w-42 items-center gap-2">
                            <Meter
                              value={h.cpuPercent}
                              max={100}
                              tone="level"
                              className="w-14"
                            />
                            <span className="w-9 text-end">
                              {formatValue(h.cpuPercent, "percent")}
                            </span>
                            <Sparkline
                              points={h.cpuLine?.points ?? []}
                              max={100}
                              className="block h-5 w-14"
                            />
                          </div>
                          {h.cores != null && h.coresUsed != null && (
                            <span className="text-xs text-ink-muted">
                              {h.coresUsed.toFixed(1)} of ≈{h.cores} cores
                            </span>
                          )}
                        </>
                      ) : (
                        <Dash hint={noFigure(s.id)} />
                      )}
                    </td>
                    <td className={dim}>
                      {h.memoryPercent != null ? (
                        <>
                          <Meter
                            value={h.memoryPercent}
                            max={100}
                            tone="level"
                            className="w-24"
                          />
                          <span className="text-xs whitespace-nowrap text-ink-muted">
                            {formatValue(h.memory, "bytes")}
                            {h.memoryTotal != null &&
                              ` / ≈${formatValue(h.memoryTotal, "bytes")}`}
                          </span>
                        </>
                      ) : (
                        <Dash hint={noFigure(s.id)} />
                      )}
                    </td>
                    <td className={cx("whitespace-nowrap", dim)}>
                      {h.disk != null ? (
                        formatValue(h.disk, "bytes")
                      ) : (
                        <Dash hint={noFigure(s.id)} />
                      )}
                    </td>
                    <td className={cx("text-end", dim)}>
                      {h.load != null ? (
                        h.load.toFixed(2)
                      ) : (
                        <Dash hint={noFigure(s.id)} />
                      )}
                    </td>
                    <td className="whitespace-nowrap">
                      {s.agent_version ? (
                        <Badge
                          mono
                          tone={
                            newest && s.agent_version !== newest
                              ? "warn"
                              : undefined
                          }
                        >
                          {s.agent_version}
                        </Badge>
                      ) : (
                        <span className="text-ink-faint">No agent yet</span>
                      )}
                      <div
                        className={cx(
                          "text-xs",
                          s.stale ? "text-warn" : "text-ink-muted"
                        )}
                      >
                        {s.stale ? "silent · seen " : "seen "}
                        <TimeAgo time={s.last_seen_at} />
                      </div>
                    </td>
                  </tr>
                );
              })}
              {shown.length === 0 && (
                <EmptyRow columns={9}>No servers.</EmptyRow>
              )}
            </tbody>
          </Table>
        </div>
        <CardFooter>
          Meters show the newest point of the last hour; they turn amber above
          75% and red above 90%. ≈ marks a total worked out from used and share.
          {capped && " — means only the 10 busiest servers have figures."}
          {silent.length > 0 &&
            " Dimmed rows: the last figure before the server went quiet."}
          {historyCode(now.error) === "off" && <HistoryOff />}
          {historyCode(now.error) === "unavailable" && <HistoryUnavailable />}
        </CardFooter>
      </Card>

      <ChartGrid label="Regions and attention">
        <Card>
          <CardHeader>
            <span>By region</span>
            <Link href="/map" className="text-xs font-normal">
              Open map
            </Link>
          </CardHeader>
          <div className="relative overflow-x-auto">
            <Table>
              <thead>
                <tr>
                  <th scope="col">Region</th>
                  <th scope="col">Servers</th>
                  <th scope="col" className="text-end">
                    Containers
                  </th>
                  <th scope="col">CPU</th>
                  <th scope="col" className="text-end">
                    Memory
                  </th>
                </tr>
              </thead>
              <tbody>
                {byRegion.map((g) => (
                  <tr key={g.name}>
                    <th scope="row">
                      <div className="flex items-center gap-2">
                        <Dot tone={g.silent ? "warn" : "ok"} />
                        {g.name}
                      </div>
                      <div className="text-xs font-normal text-ink-muted">
                        {g.where}
                      </div>
                    </th>
                    <td className="text-xs">
                      {g.members.map((s) => s.short_name).join(", ")}
                      {g.silent && " (silent)"}
                    </td>
                    <td className="text-end">{g.containers}</td>
                    <td>
                      {g.cpuShare != null ? (
                        <div className="flex items-center gap-2">
                          <Meter
                            value={g.cpuShare}
                            max={100}
                            className="w-16"
                          />
                          <span className="text-xs text-ink-muted">
                            {formatValue(g.cpuShare, "percent")}
                          </span>
                        </div>
                      ) : (
                        <span className="text-ink-faint">no data</span>
                      )}
                    </td>
                    <td className="text-end whitespace-nowrap">
                      {g.memUsed != null
                        ? `${formatValue(g.memUsed, "bytes")}${g.memTotal != null ? ` / ≈${formatValue(g.memTotal, "bytes")}` : ""}`
                        : "no data"}
                    </td>
                  </tr>
                ))}
                {byRegion.length === 0 && (
                  <EmptyRow columns={5}>No server has a region label.</EmptyRow>
                )}
              </tbody>
            </Table>
          </div>
          {containers > 0 && byRegion.length > 0 && (
            <div className="flex flex-col gap-2 border-t border-line p-4">
              <span className="text-xs text-ink-muted">
                Where the {containers} containers run
              </span>
              <StackBar
                parts={byRegion.map((g, i) => ({
                  label: g.name,
                  value: g.containers,
                  tone: toneAt(i)
                }))}
              />
              <Legend
                items={byRegion.map((g, i) => ({
                  label: `${g.name} ${g.containers}`,
                  tone: toneAt(i)
                }))}
              />
            </div>
          )}
        </Card>

        <Card>
          <CardHeader>
            <span>Needs attention</span>
            <span className="text-xs font-normal text-ink-muted">
              {attention.length} {attention.length === 1 ? "item" : "items"}
            </span>
          </CardHeader>
          <ul>
            {attention.map((a) => (
              <li
                key={a.key}
                className="flex items-start gap-3 border-b border-line px-4 py-3 last:border-b-0"
              >
                <Badge tone={a.tone}>{a.badge}</Badge>
                <div className="min-w-0 flex-1">
                  <div>{a.title}</div>
                  <div className="text-xs text-ink-muted">{a.meta}</div>
                </div>
              </li>
            ))}
            {attention.length === 0 && (
              <li className="px-4 py-6 text-center text-ink-faint">
                Nothing needs attention.
              </li>
            )}
          </ul>
        </Card>
      </ChartGrid>
    </div>
  );
};

// A select that narrows the list, with its label for screen readers.
const Pick = ({
  label,
  all,
  value,
  options,
  onChange
}: {
  label: string;
  all: string;
  value: string;
  options: string[];
  onChange: (value: string) => void;
}) => {
  const id = `pick-${label.toLowerCase()}`;
  return (
    <>
      <label htmlFor={id} className="sr-only">
        {label}
      </label>
      <select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">{all}</option>
        {options.map((o) => (
          <option key={o} value={o}>
            {o}
          </option>
        ))}
      </select>
    </>
  );
};

// Agent versions order by their numbers, 0.8.7 before 0.9.2.
const compareVersions = (a: string, b: string): number => {
  const x = a.split(".").map((n) => Number.parseInt(n, 10) || 0);
  const y = b.split(".").map((n) => Number.parseInt(n, 10) || 0);
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const d = (x[i] ?? 0) - (y[i] ?? 0);
    if (d !== 0) return d;
  }
  return 0;
};

// A figure the history does not have: a dash, and with hint the reason.
const Dash = ({ hint }: { hint: boolean }) => {
  return hint ? (
    <span className="text-ink-faint" data-tooltip={CAPPED}>
      —
    </span>
  ) : (
    <span className="text-ink-faint">no data</span>
  );
};
