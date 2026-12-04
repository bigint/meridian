"use client";

import { type UseQueryResult, useQueries } from "@tanstack/react-query";
import Link from "next/link";
import { formatValue, type Range } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { Sparkline } from "@/components/charts/sparkline";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { queries } from "@/lib/api/queries";
import { Panel } from "./panel";
import { averageRate, type Series, weightedMean, windowLabel } from "./series";

type Read = UseQueryResult<Series>;

// A listed service's id; null for the "other" line, which is many services.
const serviceOf = (group: string | null | undefined): number | null => {
  const id = Number(group);
  return Number.isInteger(id) && id > 0 ? id : null;
};

// Each service's requests a minute averaged over the range (avg/min, as on
// every page), server errors and p95, with its requests as a sparkline.
// Errors are a mean weighted by the requests of each step, which is the
// range's rate. A p95 can't be put together from each step's p95, so it is
// read from each service's own summary: the figure its page shows. The
// "other" line has none.
export const ByService = ({
  requests,
  errors,
  range
}: {
  requests: Read;
  errors: Read;
  range: Range;
}) => {
  const ids = (requests.data?.series ?? [])
    .map((line) => serviceOf(line.group))
    .filter((id): id is number => id !== null);
  const summaries = useQueries({
    queries: ids.map((id) => ({
      ...queries.historySummary({ scope: "service", id, range }),
      enabled: historyCode(requests.error) === null
    }))
  });
  const latencyOf = (id: number | null) => {
    const read = id === null ? undefined : summaries[ids.indexOf(id)];
    return {
      loading: read?.isPending ?? false,
      value: read?.data?.tiles.find((t) => t.key === "p95")?.value ?? null
    };
  };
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
              error: errors.data?.series.find((l) => l.group === line.group)
            }))
            .sort((a, b) => (b.rate ?? 0) - (a.rate ?? 0));
          return (
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">Service</th>
                    <th scope="col" className="text-end">
                      Avg/min
                    </th>
                    <th scope="col" className="text-end">
                      Errors
                    </th>
                    <th scope="col" className="text-end">
                      p95
                    </th>
                    <th scope="col">Trend</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.length === 0 && (
                    <EmptyRow columns={5}>No requests in this range.</EmptyRow>
                  )}
                  {rows.map(({ line, rate, error }) => {
                    const share = error
                      ? weightedMean(error.points, line.points)
                      : null;
                    const id = serviceOf(line.group);
                    const latency = latencyOf(id);
                    return (
                      <tr key={line.key}>
                        <td>
                          {id !== null ? (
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
                          {latency.loading ? (
                            <span role="status">
                              <Icon
                                name="spinner"
                                size={12}
                                className="inline text-ink-subtle motion-safe:animate-spin"
                              />
                              <span className="sr-only">Loading…</span>
                            </span>
                          ) : (
                            formatValue(latency.value, "ms")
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
};
