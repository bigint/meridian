import { useQuery } from "@tanstack/react-query";
import { formatValue, RANGE_NOTE } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { ChartGrid } from "@/components/charts/stat-tile";
import { SummaryTiles } from "@/components/charts/summary-tiles";
import { Spinner, settled } from "@/components/pending";
import { Card, CardHeader } from "@/components/ui/card";
import { dotClass } from "@/components/ui/status";
import { queries } from "@/lib/api/queries";
import { DiskChart, MetricCharts, ReplicaCharts } from "./metric-charts";
import { METRICS } from "./metric-series";
import { StatusCodes } from "./status-codes";
import { type Window, WindowNote, windowOf } from "./window";

// A card beside the charts: a title line, its content, and a faint note
// when the answer covers less than the range.
const Panel = ({
  title,
  meta,
  window,
  children
}: {
  title: string;
  meta?: React.ReactNode;
  window?: Window;
  children: React.ReactNode;
}) => {
  return (
    <Card as="section" className="flex min-w-0 flex-col" aria-label={title}>
      <CardHeader title={title}>
        {meta && (
          <span className="text-xs font-normal text-ink-muted">{meta}</span>
        )}
      </CardHeader>
      {children}
      {window && (
        <WindowNote
          window={window}
          className="border-t border-line px-4 py-2.5"
        />
      )}
    </Card>
  );
};

// The Metrics tab: the service's traffic, latency and resources over a
// range, with its deploys marked, from history.
export const ServiceMetrics = ({ serviceId }: { serviceId: string }) => {
  const [range, setRange] = useRange("24h");
  const scope = { scope: "service" as const, id: serviceId, range };
  const summary = useQuery(queries.historySummary(scope));
  const series = useQuery(
    queries.historySeries({ ...scope, metrics: METRICS })
  );
  const replicas = useQuery(
    queries.historySeries({
      ...scope,
      metrics: "cpu,memory,network_tx",
      by: "replica"
    })
  );
  const statuses = useQuery(
    queries.historyTop({ ...scope, by: "status", limit: 50 })
  );
  const statusWindow = windowOf(range, statuses.data);
  // Every panel shows at once, when all four reads have answered, so none
  // pushes the others down as it lands.
  const whole = settled([summary, series, replicas, statuses]);

  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <RangePicker value={range} onChange={setRange} />
        <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
        <span className="ms-auto inline-flex items-center gap-2 text-xs text-ink-muted">
          <span className={dotClass("accent")} aria-hidden="true" />
          Deploys marked on every chart
        </span>
      </div>
      {!whole ? (
        <Spinner />
      ) : (
        <>
          <HistoryState query={summary}>
            {(data) => {
              const window = windowOf(range, data);
              return (
                <div className="flex flex-col gap-2">
                  <SummaryTiles
                    summary={data}
                    window={window}
                    label="Summary"
                  />
                  <WindowNote window={window} />
                </div>
              );
            }}
          </HistoryState>
          <HistoryState query={series}>
            {(data) => (
              <MetricCharts data={data} summary={summary.data} range={range} />
            )}
          </HistoryState>
          <div className="flex flex-col gap-2">
            <ChartGrid label="Disk and replicas">
              <HistoryState query={series}>
                {(data) => <DiskChart data={data} range={range} />}
              </HistoryState>
              <HistoryState query={replicas}>
                {(data) => <ReplicaCharts data={data} range={range} />}
              </HistoryState>
            </ChartGrid>
            {replicas.data && (
              <WindowNote window={windowOf(range, replicas.data)} />
            )}
          </div>
          <ChartGrid label="Requests">
            <Panel
              title="Status codes"
              meta={
                statuses.data
                  ? `${formatValue(
                      statuses.data.rows.reduce(
                        (sum, r) => sum + r.requests,
                        0
                      ),
                      "count"
                    )} requests · ${statusWindow.label}`
                  : undefined
              }
              window={statusWindow}
            >
              <HistoryState query={statuses}>
                {(data) => <StatusCodes rows={data.rows} />}
              </HistoryState>
            </Panel>
          </ChartGrid>
        </>
      )}
    </>
  );
};
