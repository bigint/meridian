import { formatValue } from "@/components/charts/format";
import { EmptyRow, Table } from "@/components/ui/table";
import type { components } from "@/lib/api/schema";
import { CardBody, CardFoot, SettingsCard } from "./layout";

type Observability = components["schemas"]["Observability"];

// What each of Meridian's tables holds, and which retention keeps it: raw
// 10-second samples for 7 days, per-minute rows for the metrics days, and
// logs and requests for the events days.
const tables: Record<
  string,
  { holds: string; kept: "raw" | "metrics" | "events" }
> = {
  host_metrics: { holds: "Server samples, every 10 s", kept: "raw" },
  container_metrics: { holds: "Container samples, every 10 s", kept: "raw" },
  host_metrics_1m: { holds: "Server metrics per minute", kept: "metrics" },
  container_metrics_1m: {
    holds: "Container metrics per minute",
    kept: "metrics"
  },
  logs: { holds: "Runtime log lines", kept: "events" },
  build_logs: { holds: "Build log lines", kept: "events" },
  http: { holds: "HTTP requests", kept: "events" },
  http_1m: { holds: "Request counts and latency per minute", kept: "metrics" }
};

const RAW_DAYS = 7;

const keptFor = (o: Observability, table: string): string => {
  const kept = tables[table]?.kept;
  if (kept === "raw") return `${RAW_DAYS} d`;
  if (kept === "metrics") return `${o.metrics_days} d`;
  if (kept === "events") return `${o.event_days} d`;
  return "—";
};

// totalOf is what Meridian keeps in ClickHouse, on disk: "3.4 GB".
export const totalOf = (o: Observability): number => {
  return o.tables.reduce((sum, t) => sum + t.bytes, 0);
};

// StorageCard lists Meridian's tables in ClickHouse: rows, size on disk and
// how long each is kept.
export const StorageCard = ({ o }: { o: Observability }) => {
  const rows = o.tables.reduce((sum, t) => sum + t.rows, 0);
  // The boards' order: each family's raw table, then its per-minute one.
  // A table this page doesn't know goes last.
  const order = Object.keys(tables);
  const rank = (name: string) =>
    order.includes(name) ? order.indexOf(name) : order.length;
  const list = [...o.tables].sort((a, b) => rank(a.table) - rank(b.table));
  return (
    <SettingsCard
      id="storage"
      title="Storage"
      end={
        o.ready
          ? `${formatValue(totalOf(o), "bytes")} on disk · ${formatValue(rows, "count")} rows`
          : undefined
      }
    >
      {o.ready ? (
        <div className="relative overflow-x-auto">
          <Table className="w-full">
            <thead>
              <tr>
                <th className="text-start">Table</th>
                <th className="text-start">Holds</th>
                <th className="text-end">Rows</th>
                <th className="text-end">On disk</th>
                <th className="text-end">Kept</th>
              </tr>
            </thead>
            <tbody>
              {list.length === 0 && (
                <EmptyRow columns={5}>No tables yet.</EmptyRow>
              )}
              {list.map((t) => (
                <tr key={t.table}>
                  <td className="font-mono text-ink">{t.table}</td>
                  <td>{tables[t.table]?.holds ?? ""}</td>
                  <td className="text-end text-ink tabular-nums">
                    {formatValue(t.rows, "count")}
                  </td>
                  <td className="text-end text-ink tabular-nums">
                    {formatValue(t.bytes, "bytes")}
                  </td>
                  <td className="text-end text-ink tabular-nums">
                    {keptFor(o, t.table)}
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        </div>
      ) : (
        <CardBody>
          <p className="text-ink-muted">
            History is unavailable: ClickHouse isn&apos;t answering.
          </p>
        </CardBody>
      )}
      <CardFoot>
        <span>
          Read from ClickHouse&apos;s{" "}
          <span className="font-mono">system.parts</span>, compressed size.
        </span>
      </CardFoot>
    </SettingsCard>
  );
};
