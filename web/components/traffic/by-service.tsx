"use client";

import type { UseQueryResult } from "@tanstack/react-query";
import Link from "next/link";
import { formatValue } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Sparkline } from "@/components/charts/sparkline";
import { Badge } from "@/components/page";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { Panel } from "./panel";
import { averageRate, type Series, weightedMean, windowLabel } from "./series";

type Read = UseQueryResult<Series>;

// Each service's requests a minute averaged over the range (avg/min, as on
// every page), server errors and p95, with its requests as a sparkline. Errors and p95 are means weighted by the
// requests of each step.
export function ByService({
  requests,
  errors,
  p95,
  range
}: {
  requests: Read;
  errors: Read;
  p95: Read;
  range: string;
}) {
  return (
    <Panel
      title="By service"
      note={windowLabel(range, requests.data?.warnings)}
      warnings={requests.data?.warnings}
    >
      <HistoryState query={requests}>
        {(series) => {
          const rows = series.series
            .map((line) => ({
              line,
              rate: averageRate(line.points, series),
              error: errors.data?.series.find((l) => l.group === line.group),
              latency: p95.data?.series.find((l) => l.group === line.group)
            }))
            .sort((a, b) => (b.rate ?? 0) - (a.rate ?? 0));
          return (
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th>Service</th>
                    <th className="text-end">Avg/min</th>
                    <th className="text-end">Errors</th>
                    <th className="text-end">p95</th>
                    <th>Trend</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.length === 0 && (
                    <EmptyRow columns={5}>No requests in this range.</EmptyRow>
                  )}
                  {rows.map(({ line, rate, error, latency }) => {
                    const share = error
                      ? weightedMean(error.points, line.points)
                      : null;
                    const id = Number(line.group);
                    return (
                      <tr key={line.key}>
                        <td>
                          {Number.isInteger(id) && id > 0 ? (
                            <Link href={`/services/${id}`}>{line.label}</Link>
                          ) : (
                            line.label
                          )}
                        </td>
                        <td className="text-end">
                          {formatValue(rate, "per_min")}
                        </td>
                        <td className="text-end">
                          {share != null && share >= 1 ? (
                            <Badge tone={share >= 2 ? "bad" : "warn"}>
                              {formatValue(share, "percent")}
                            </Badge>
                          ) : (
                            formatValue(share, "percent")
                          )}
                        </td>
                        <td className="text-end">
                          {formatValue(
                            latency
                              ? weightedMean(latency.points, line.points)
                              : null,
                            "ms"
                          )}
                        </td>
                        <td>
                          <Sparkline
                            points={line.points}
                            className="block h-5 w-24"
                          />
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </Table>
            </TableWrap>
          );
        }}
      </HistoryState>
    </Panel>
  );
}
