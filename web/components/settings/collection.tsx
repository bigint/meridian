import Link from "next/link";
import { Icon } from "@/components/icon";
import { EmptyRow, Table } from "@/components/ui/table";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { longTime } from "@/lib/time";
import { CardFoot, SettingsCard } from "./layout";
import { dateOf, span } from "./time";

type Observability = components["schemas"]["Observability"];
type Server = components["schemas"]["CollectServer"];
type Source = components["schemas"]["CollectSource"];

// A report older than SILENT means the agent has gone quiet. It mirrors
// server/internal/ingest/service.go StaleAfter (3 × the 15 s interval),
// the rule behind the Servers pages' Silent mark; web/components/servers
// exports no constant for it. Host metrics ship every 10 s whatever runs,
// so a host batch older than STALE needs a look, as a server's page warns.
const SILENT = 45 * 1000;
const STALE = 5 * 60 * 1000;

type Cell = { text: string; title?: string; look: "ok" | "warn" | "mute" };

const looks = { ok: "text-ink", warn: "text-warn", mute: "text-ink-muted" };

// sourceTrouble is the one rule for "this source needs a look", shared with
// a server's page: a source that never shipped is fine, and logs and requests
// are fine when quiet, since they come only when something prints or calls.
// What counts is an error or rows dropped in the last hour. Host metrics also
// count when their last batch is older than STALE (see sourceCell).
export const sourceTrouble = (source: Source | null | undefined): boolean => {
  return (
    source != null && (Boolean(source.last_error) || source.rows_dropped_1h > 0)
  );
};

// sourceCell is one source's last batch: "4 s ago", or "—" for a source
// that has shipped nothing (a builder has no logs, a node no requests). It
// warns on the source's own error, and for host metrics when quiet. Drops
// belong to the Dropped column, so a row with drops doesn't mark every cell.
const sourceCell = (
  source: Source | undefined,
  now: number,
  quietWarns: boolean
): Cell => {
  if (!source) return { text: "—", look: "mute" };
  const errored = Boolean(source.last_error);
  const last = dateOf(source.last_batch_at);
  if (!last) return { text: "—", look: errored ? "warn" : "mute" };
  const gone = now - last.getTime();
  return {
    text: `${span(gone)} ago`,
    title: `${longTime(last)} UTC`,
    look: errored || (quietWarns && gone > STALE) ? "warn" : "ok"
  };
};

type Row = {
  server: Server;
  metrics: Cell;
  logs: Cell;
  http: Cell;
  dropped: Cell;
  error: Cell;
};

const rowOf = (server: Server, now: number): Row => {
  const reported = dateOf(server.reported_at);
  if (!reported) {
    const none: Cell = { text: "—", look: "mute" };
    return {
      server,
      metrics: none,
      logs: none,
      http: none,
      dropped: none,
      error: { text: "No collection report yet.", look: "mute" }
    };
  }
  const quiet = now - reported.getTime();
  if (quiet > SILENT) {
    const cell: Cell = {
      text: `no report for ${span(quiet)}`,
      title: `Last report ${longTime(reported)} UTC`,
      look: "warn"
    };
    return {
      server,
      metrics: cell,
      logs: cell,
      http: cell,
      dropped: { text: "—", look: "mute" },
      error: { text: "—", look: "mute" }
    };
  }
  const s = server.sources;
  const all = Object.values(s);
  const dropped = all.reduce((sum, x) => sum + x.rows_dropped_1h, 0);
  const errors = [
    ...new Set(all.map((x) => x.last_error).filter((e): e is string => !!e))
  ];
  return {
    server,
    // Container metrics come only from service containers; their error and
    // drops show in the last two columns, not in Metrics.
    metrics: sourceCell(s.host_metrics, now, true),
    logs: sourceCell(s.logs, now, false),
    http: sourceCell(s.http, now, false),
    dropped: {
      text: all.length === 0 ? "—" : dropped.toLocaleString("en-US"),
      look: dropped > 0 ? "warn" : "mute"
    },
    error:
      errors.length > 0
        ? { text: errors.join(" "), look: "warn" }
        : { text: "—", look: "mute" }
  };
};

// A server needs a look when any cell warns: no report, a quiet host, an
// error, or rows dropped in the last hour.
const needsLook = (r: Row) =>
  [r.metrics, r.logs, r.http, r.dropped, r.error].some(
    (c) => c.look === "warn"
  );

const CellText = ({ cell, wrap = false }: { cell: Cell; wrap?: boolean }) => {
  return (
    <span
      className={cx(
        "inline-flex gap-1.5",
        wrap ? "items-start" : "items-center whitespace-nowrap",
        looks[cell.look]
      )}
      data-tooltip={cell.title}
    >
      {cell.look === "warn" && (
        <Icon name="warn" className={cx("size-3.5", wrap && "mt-0.5")} />
      )}
      {cell.text}
    </span>
  );
};

// CollectionCard shows each server's collection health: when each source
// last shipped a batch, what it dropped in the last hour, and its error.
export const CollectionCard = ({ o }: { o: Observability }) => {
  const now = Date.now();
  const rows = o.servers.map((s) => rowOf(s, now));
  const troubled = rows.filter(needsLook).length;
  const summary =
    rows.length === 0
      ? "No servers yet"
      : troubled > 0
        ? `${troubled} of ${rows.length} ${rows.length === 1 ? "server needs" : "servers need"} a look`
        : `All ${rows.length} ${rows.length === 1 ? "server" : "servers"} collecting`;
  return (
    <SettingsCard id="collection" title="Collection" end={summary}>
      <div className="relative overflow-x-auto">
        <Table className="w-full">
          <thead>
            <tr>
              <th className="text-start">Server</th>
              <th className="text-start">Metrics</th>
              <th className="text-start">Logs</th>
              <th className="text-start">HTTP</th>
              <th className="text-end">Dropped, last hour</th>
              <th className="text-start">Error</th>
            </tr>
          </thead>
          <tbody>
            {rows.length === 0 && (
              <EmptyRow columns={6}>
                No servers yet. Add one, and its agent reports here.
              </EmptyRow>
            )}
            {rows.map((r) => (
              <tr key={r.server.server_id}>
                <td>
                  <Link
                    href={`/servers/${r.server.server_id}`}
                    className="font-medium hover:underline"
                  >
                    {r.server.name}
                  </Link>
                </td>
                <td>
                  <CellText cell={r.metrics} />
                </td>
                <td>
                  <CellText cell={r.logs} />
                </td>
                <td>
                  <CellText cell={r.http} />
                </td>
                <td
                  className={cx("text-end tabular-nums", looks[r.dropped.look])}
                >
                  {r.dropped.text}
                </td>
                <td className="min-w-48">
                  <CellText cell={r.error} wrap />
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      </div>
      <CardFoot>
        Last batch per source, from each agent&apos;s 15-second report. Warnings
        mark errors, dropped rows, host metrics quiet for 5 minutes and agents
        silent for 45 seconds; quiet logs and requests are not a problem.
      </CardFoot>
    </SettingsCard>
  );
};
