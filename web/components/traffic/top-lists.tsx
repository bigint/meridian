"use client";

import type { UseQueryResult } from "@tanstack/react-query";
import { formatValue } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Meter } from "@/components/charts/meter";
import { Badge } from "@/components/page";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { NoValue } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";
import { Panel } from "./panel";
import { statusTone } from "./requests";
import { windowLabel } from "./series";

type Top = components["schemas"]["HistoryTop"];
type Row = Top["rows"][number];
type TopRead = UseQueryResult<Top>;

// The share of requests that were server errors, in the badge tone it
// deserves: quiet below 1%, warning from 1%, bad from 2%.
const Errors = ({ row }: { row: Row }) => {
  if (row.requests === 0) return <NoValue />;
  const share = (row.errors / row.requests) * 100;
  const text = formatValue(share, "percent");
  if (share >= 2) return <Badge tone="bad">{text}</Badge>;
  if (share >= 1) return <Badge tone="warn">{text}</Badge>;
  return <>{text}</>;
};

const regions = (() => {
  try {
    return new Intl.DisplayNames(["en"], { type: "region" });
  } catch {
    return null;
  }
})();

const regionName = (code: string): string => {
  if (!/^[A-Za-z]{2}$/.test(code)) return code === "" ? "Unknown" : code;
  try {
    return regions?.of(code) ?? code;
  } catch {
    return code;
  }
};

export const TopPaths = ({ read, range }: { read: TopRead; range: string }) => {
  return (
    <Panel
      title="Top paths"
      note={`by requests · ${windowLabel(range, read.data?.warnings)}`}
      warnings={read.data?.warnings}
    >
      <HistoryState query={read}>
        {(top) => (
          <TableWrap>
            <Table>
              <thead>
                <tr>
                  <th scope="col">Path</th>
                  <th scope="col" className="text-end">
                    Requests
                  </th>
                  <th scope="col" className="text-end">
                    p95
                  </th>
                  <th scope="col" className="text-end">
                    Errors
                  </th>
                </tr>
              </thead>
              <tbody>
                {top.rows.length === 0 && (
                  <EmptyRow columns={4}>No requests in this range.</EmptyRow>
                )}
                {top.rows.map((r) => (
                  <tr key={r.key}>
                    <td className="font-mono">{r.key === "" ? "/" : r.key}</td>
                    <td className="text-end">
                      {formatValue(r.requests, "count")}
                    </td>
                    <td className="text-end">{formatValue(r.p95, "ms")}</td>
                    <td className="text-end">
                      <Errors row={r} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </Table>
          </TableWrap>
        )}
      </HistoryState>
    </Panel>
  );
};

// The share column: a meter and the percentage.
const Share = ({ value, total }: { value: number; total: number }) => {
  const share = total > 0 ? value / total : 0;
  return (
    <div className="flex items-center gap-2">
      <Meter value={value} max={total} className="min-w-16 flex-1" />
      <span className="w-10 text-end text-xs text-ink-muted">
        {formatValue(share * 100, "percent")}
      </span>
    </div>
  );
};

// Countries by requests, the rest of the range's total as "others".
export const TopCountries = ({
  read,
  total,
  range
}: {
  read: TopRead;
  // Every request in the range, from the summary.
  total: number | null;
  range: string;
}) => {
  return (
    <Panel
      title="Top countries"
      note={`from cf-ipcountry · ${windowLabel(range, read.data?.warnings)}`}
      warnings={read.data?.warnings}
    >
      <HistoryState query={read}>
        {(top) => {
          const listed = top.rows.reduce((n, r) => n + r.requests, 0);
          const all = Math.max(total ?? listed, listed);
          const others = all - listed;
          return (
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">Country</th>
                    <th scope="col" className="text-end">
                      Requests
                    </th>
                    <th scope="col" className="w-2/5">
                      Share
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {top.rows.length === 0 && (
                    <EmptyRow columns={3}>No requests in this range.</EmptyRow>
                  )}
                  {top.rows.map((r) => (
                    <tr key={r.key}>
                      <td>
                        {regionName(r.key)}{" "}
                        {r.key !== "" && (
                          <span className="font-mono text-xs text-ink-muted">
                            {r.key}
                          </span>
                        )}
                      </td>
                      <td className="text-end">
                        {formatValue(r.requests, "count")}
                      </td>
                      <td>
                        <Share value={r.requests} total={all} />
                      </td>
                    </tr>
                  ))}
                  {others > 0 && (
                    <tr>
                      <td className="text-ink-muted">Others</td>
                      <td className="text-end">
                        {formatValue(others, "count")}
                      </td>
                      <td>
                        <Share value={others} total={all} />
                      </td>
                    </tr>
                  )}
                </tbody>
              </Table>
            </TableWrap>
          );
        }}
      </HistoryState>
    </Panel>
  );
};

export const TopStatuses = ({
  read,
  total,
  range
}: {
  read: TopRead;
  total: number | null;
  range: string;
}) => {
  return (
    <Panel
      title="Top statuses"
      note={`by requests · ${windowLabel(range, read.data?.warnings)}`}
      warnings={read.data?.warnings}
    >
      <HistoryState query={read}>
        {(top) => {
          const listed = top.rows.reduce((n, r) => n + r.requests, 0);
          const all = Math.max(total ?? listed, listed);
          return (
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">Status</th>
                    <th scope="col" className="text-end">
                      Requests
                    </th>
                    <th scope="col" className="text-end">
                      p95
                    </th>
                    <th scope="col" className="w-2/5">
                      Share
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {top.rows.length === 0 && (
                    <EmptyRow columns={4}>No requests in this range.</EmptyRow>
                  )}
                  {top.rows.map((r) => (
                    <tr key={r.key}>
                      <td>
                        <Badge tone={statusTone(Number(r.key))} mono>
                          {r.key}
                        </Badge>
                      </td>
                      <td className="text-end">
                        {formatValue(r.requests, "count")}
                      </td>
                      <td className="text-end">{formatValue(r.p95, "ms")}</td>
                      <td>
                        <Share value={r.requests} total={all} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            </TableWrap>
          );
        }}
      </HistoryState>
    </Panel>
  );
};
