import { formatValue } from "@/components/charts/format";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Table, TableWrap } from "@/components/ui/table";
import type { ClickHouseHealth } from "@/lib/api/types";

type ClickHouse = ClickHouseHealth;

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
  http: { holds: "HTTP requests", kept: "events" },
  http_1m: { holds: "Request counts and latency per minute", kept: "metrics" },
  http_split_1m: {
    holds: "Requests per minute by status and country",
    kept: "metrics"
  }
};

const RAW_DAYS = 7;

const keptFor = (ch: ClickHouse, table: string): string => {
  const kept = tables[table]?.kept;
  if (kept === "raw") return `${RAW_DAYS} d`;
  if (kept === "metrics") return `${ch.metrics_days} d`;
  return `${ch.event_days} d`;
};

export const totalOf = (ch: ClickHouse): number => {
  return ch.tables.reduce((sum, t) => sum + t.bytes, 0);
};

export const StorageCard = ({ ch }: { ch: ClickHouse }) => {
  const rows = ch.tables.reduce((sum, t) => sum + t.rows, 0);
  const order = Object.keys(tables);
  const rank = (name: string) => order.indexOf(name);
  const list = [...ch.tables].sort((a, b) => rank(a.table) - rank(b.table));
  return (
    <Card
      as="section"
      id="storage"
      aria-labelledby="h-storage"
      className="min-w-0"
    >
      <CardHeader id="h-storage" title="Storage">
        {ch.ready && (
          <span className="text-xs font-normal text-ink-muted">
            {formatValue(totalOf(ch), "bytes")} on disk ·{" "}
            {formatValue(rows, "count")} rows
          </span>
        )}
      </CardHeader>
      {ch.ready ? (
        <TableWrap flush>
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
              {list.map((t) => (
                <tr key={t.table}>
                  <td className="font-mono text-ink">{t.table}</td>
                  <td>{tables[t.table]?.holds}</td>
                  <td className="text-end text-ink tabular-nums">
                    {formatValue(t.rows, "count")}
                  </td>
                  <td className="text-end text-ink tabular-nums">
                    {formatValue(t.bytes, "bytes")}
                  </td>
                  <td className="text-end text-ink tabular-nums">
                    {keptFor(ch, t.table)}
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        </TableWrap>
      ) : (
        <CardBody>
          <p className="text-ink-muted">
            History is unavailable: ClickHouse isn&apos;t answering.
          </p>
        </CardBody>
      )}
    </Card>
  );
};
