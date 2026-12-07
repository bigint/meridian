import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { RANGE_WORDS } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { SummaryTiles } from "@/components/charts/summary-tiles";
import { Spinner, settled } from "@/components/pending";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { queries } from "@/lib/api/queries";
import { usePrefs } from "@/lib/prefs";
import { MetricCharts } from "./metric-charts";
import { METRICS } from "./metric-series";
import { ReplicaChips } from "./replica-chips";
import { WindowNote, windowOf } from "./window";

const capital = (words: string) =>
  words.charAt(0).toUpperCase() + words.slice(1);

export const ServiceMetrics = ({ serviceId }: { serviceId: string }) => {
  const [range, setRange] = useRange();
  const split = usePrefs((p) => p.metricsSplit);
  const setPref = usePrefs((p) => p.setPref);
  const [pinned, setPinned] = useState<string | null>(null);
  const [peek, setPeek] = useState<string | null>(null);
  const scope = { scope: "service" as const, id: serviceId, range };
  const series = useQuery(
    queries.historySeries({ ...scope, metrics: METRICS })
  );
  const replicas = useQuery({
    ...queries.historySeries({
      ...scope,
      metrics: "cpu,memory,network_tx",
      by: "replica"
    }),
    enabled: split
  });
  const summary = useQuery(queries.historySummary(scope));
  const whole = settled(
    split ? [series, summary, replicas] : [series, summary]
  );
  const focus = split ? (peek ?? pinned) : undefined;

  return (
    <>
      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <RangePicker value={range} onChange={setRange} />
          <span className="text-xs text-ink-muted">
            {capital(RANGE_WORDS[range])}
          </span>
          <div className="ms-auto">
            <Segmented role="group" aria-label="Show">
              {(["Sum", "Replicas"] as const).map((label) => (
                <button
                  key={label}
                  type="button"
                  aria-pressed={split === (label === "Replicas")}
                  onClick={() => setPref("metricsSplit", label === "Replicas")}
                  className={segmentClass()}
                >
                  {label}
                </button>
              ))}
            </Segmented>
          </div>
        </div>
        {whole && (
          <HistoryState query={summary}>
            {(data) => (
              <SummaryTiles
                summary={data}
                window={windowOf(range, data)}
                label="Service summary"
              />
            )}
          </HistoryState>
        )}
        {split && replicas.data && (
          <ReplicaChips
            data={replicas.data}
            pinned={pinned}
            focus={focus ?? null}
            onPin={setPinned}
            onPeek={setPeek}
          />
        )}
      </div>
      {!whole ? (
        <Spinner />
      ) : (
        <HistoryState query={series}>
          {(data) => (
            <div className="flex flex-col gap-2">
              <MetricCharts
                data={data}
                replicas={split ? replicas.data : undefined}
                focus={focus}
                range={range}
              />
              <WindowNote window={windowOf(range, data)} />
            </div>
          )}
        </HistoryState>
      )}
    </>
  );
};
