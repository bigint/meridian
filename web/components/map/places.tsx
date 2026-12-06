import { useQuery } from "@tanstack/react-query";
import { VersionCell } from "@/components/board/state";
import { formatValue } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Meter } from "@/components/charts/meter";
import { Icon, iconOf } from "@/components/icon";
import { Link } from "@/components/link";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { StatusBadge } from "@/components/ui/status";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { NoValue } from "@/components/ui/text";
import { ink } from "@/components/ui/tone";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { driftLook } from "@/lib/states";
import { pluralize } from "@/lib/text";
import { asId } from "@/lib/uuid";
import type { WorldMap } from "./world";

// The servers of a place: those with containers there and, for a place of one
// server, the server its link points at (the API names no others).
const serverIds = (site: WorldMap["sites"][number]): string[] => {
  const ids = new Set(site.cells.map((c) => c.server_id));
  const id = asId(/^\/servers\/([^/]+)$/.exec(site.href)?.[1]);
  if (id) ids.add(id);
  return [...ids];
};

const north = (v: number) => `${Math.abs(v).toFixed(2)} ${v < 0 ? "S" : "N"}`;
const east = (v: number) => `${Math.abs(v).toFixed(2)} ${v < 0 ? "W" : "E"}`;

type Figures = {
  requests: number | null;
  p95: number | null;
  cpu: number | null;
};

// How many of the latest completed steps a figure averages: the last 5
// minutes at the hour range's 30 s step.
const WINDOW = 10;

// The mean of each server's metric over the last WINDOW completed steps, the
// step still running left out and blanks skipped, so a row never mixes
// windows. Keyed "metric:server id".
const recent = (
  series: {
    metric: string;
    group: string | null;
    points: (number | null)[][];
  }[],
  step: number,
  now: number
): Map<string, number> => {
  const out = new Map<string, number>();
  for (const line of series) {
    if (line.group == null || line.group === "other") continue;
    const done = line.points.filter((p) => (p[0] ?? 0) + step <= now);
    const values = done
      .slice(-WINDOW)
      .flatMap((p) => (p[1] == null ? [] : [p[1]]));
    if (values.length) {
      out.set(
        `${line.metric}:${line.group}`,
        values.reduce((x, y) => x + y, 0) / values.length
      );
    }
  }
  return out;
};

// A place's figures from its servers' means: requests add up, the slowest
// p95 stands for the place (percentiles don't add) and CPU is the mean.
const figures = (ids: string[], last: Map<string, number>): Figures => {
  const pick = (metric: string) =>
    ids.flatMap((id) => {
      const v = last.get(`${metric}:${id}`);
      return v === undefined ? [] : [v];
    });
  const requests = pick("requests");
  const p95 = pick("p95");
  const cpu = pick("cpu_percent");
  return {
    requests: requests.length ? requests.reduce((a, b) => a + b, 0) : null,
    p95: p95.length ? Math.max(...p95) : null,
    cpu: cpu.length ? cpu.reduce((a, b) => a + b, 0) / cpu.length : null
  };
};

// Every place: which servers are there, what runs on them and whether their
// agents are heard.
export const Places = ({ map }: { map: WorldMap }) => {
  const services = new Map(map.services.map((a) => [a.id, a]));
  const servers = new Map(map.servers.map((s) => [s.id, s]));
  const all = useQuery(queries.servers());
  const where = new Map((all.data?.servers ?? []).map((s) => [s.id, s]));
  const history = useQuery(
    queries.historySeries({
      scope: "fleet",
      metrics: "requests,p95,cpu_percent",
      range: "1h",
      by: "server"
    })
  );
  const last = recent(
    history.data?.series ?? [],
    history.data?.step ?? 30,
    Date.now() / 1000
  );
  // `by=server` keeps the 10 busiest servers per metric.
  const capped =
    new Set(
      (history.data?.series ?? [])
        .filter((l) => l.group && l.group !== "other")
        .map((l) => l.group)
    ).size >= 10;
  const FIGURES_HINT = "Only the 10 busiest servers have figures";
  const missing = (ids: string[], f: Figures) =>
    capped &&
    ids.length > 0 &&
    f.requests == null &&
    f.p95 == null &&
    f.cpu == null;
  return (
    <Card as="section" aria-label="Places">
      <CardHeader title="Places">
        <span className="text-xs font-normal text-ink-muted">
          {pluralize(map.sites.length, "place")}
        </span>
      </CardHeader>
      {history.isError && (
        <div className="border-b border-line px-4 py-2.5">
          <HistoryState query={history}>{() => null}</HistoryState>
        </div>
      )}
      <TableWrap flush>
        <Table>
          <thead>
            <tr>
              <th scope="col">Place</th>
              <th scope="col">Region</th>
              <th scope="col">Servers</th>
              <th scope="col">Running</th>
              <th scope="col">Agents</th>
              <th scope="col" className="text-end">
                Req/min, last 5 min
              </th>
              <th scope="col" className="text-end">
                p95 from here, last 5 min
              </th>
              <th scope="col">CPU, last 5 min</th>
            </tr>
          </thead>
          <tbody>
            {map.sites.map((site) => {
              const ids = serverIds(site);
              const at = ids
                .map((id) => where.get(id))
                .find((s) => s?.latitude != null && s?.longitude != null);
              const f = figures(ids, last);
              const hint = missing(ids, f) ? FIGURES_HINT : undefined;
              return (
                <tr key={site.key}>
                  <th scope="row">
                    <Link
                      href={site.href}
                      className="inline-flex items-center gap-2"
                    >
                      <span
                        className={cx(
                          "contents",
                          ink[driftLook(site.state).tone]
                        )}
                      >
                        <Icon name={iconOf(site.state)} />
                      </span>
                      <span className="sr-only">
                        {driftLook(site.state).label}:{" "}
                      </span>
                      {site.name}
                    </Link>
                    <span className="block text-xs font-normal text-ink-muted">
                      {pluralize(site.servers_count, "server")}
                    </span>
                    {at?.latitude != null && at.longitude != null && (
                      <span className="block font-mono text-xs font-normal text-ink-muted">
                        {north(at.latitude)}, {east(at.longitude)}
                      </span>
                    )}
                  </th>
                  <td className="font-mono text-xs whitespace-nowrap">
                    {site.regions || <NoValue />}
                  </td>
                  <td className="whitespace-nowrap">
                    {ids.length ? (
                      ids.map((id, i) => (
                        <span key={id}>
                          {i > 0 && ", "}
                          <Link
                            href={`/servers/${id}`}
                            className="font-mono text-xs"
                          >
                            {servers.get(id)?.name ?? id}
                          </Link>
                        </span>
                      ))
                    ) : (
                      <NoValue />
                    )}
                  </td>
                  <td>
                    <div className="flex max-w-96 flex-wrap gap-1">
                      {site.cells.map((cell) => (
                        <VersionCell
                          key={`${cell.service_id}-${cell.server_id}`}
                          cell={cell}
                          service={services.get(cell.service_id)}
                          server={servers.get(cell.server_id)}
                        />
                      ))}
                    </div>
                  </td>
                  <td className="whitespace-nowrap">
                    {site.stale ? (
                      <StatusBadge
                        {...driftLook("stale")}
                        tone="warn"
                        label="Silent"
                      />
                    ) : (
                      <StatusBadge
                        {...driftLook("in_sync")}
                        label="Reporting"
                      />
                    )}
                  </td>
                  <td
                    className="text-end whitespace-nowrap"
                    data-tooltip={hint}
                  >
                    {site.stale && f.requests == null && !hint ? (
                      <span className="text-ink-muted">no data</span>
                    ) : (
                      formatValue(f.requests, "req/min")
                    )}
                  </td>
                  <td
                    className="text-end whitespace-nowrap"
                    data-tooltip={hint}
                  >
                    {site.stale && f.p95 == null && !hint ? (
                      <span className="text-ink-muted">no data</span>
                    ) : (
                      formatValue(f.p95, "ms")
                    )}
                  </td>
                  <td data-tooltip={hint}>
                    <div className="flex items-center gap-2">
                      <Meter
                        value={f.cpu}
                        max={100}
                        tone="level"
                        className="min-w-16 flex-1"
                      />
                      <span className="text-xs text-ink-muted">
                        {formatValue(f.cpu, "percent")}
                      </span>
                    </div>
                  </td>
                </tr>
              );
            })}
            {map.sites.length === 0 && (
              <EmptyRow columns={8}>No server has a location yet.</EmptyRow>
            )}
          </tbody>
        </Table>
      </TableWrap>
      <CardFooter>
        Req/min, p95 and CPU are each server&apos;s mean over the last 5
        completed minutes, counted by the proxies and agents; a place sums its
        requests, shows its slowest p95 and averages its CPU. {FIGURES_HINT}.
        Open <Link href="/servers">Servers</Link> to see why a place went
        silent.
      </CardFooter>
    </Card>
  );
};
