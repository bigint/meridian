"use client";

import { useQuery } from "@tanstack/react-query";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import {
  type ChartTone,
  formatValue,
  RANGE_MS,
  RANGE_WORDS,
  type Range,
  type Unit
} from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import type { Deployment } from "@/components/service/deployment";
import type { Tone } from "@/components/ui/tone";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { card, cardHead } from "./summary";

type Series = components["schemas"]["HistorySeries"];

const RANGES: Range[] = ["1h", "6h", "24h", "7d", "30d"];

// The shortest range in which the marker sits past the first quarter, so
// there is some of before to see; the longest when it went live earlier.
const rangeAround = (at: string): Range => {
  const ago = Date.now() - Date.parse(at);
  return RANGES.find((r) => ago <= RANGE_MS[r] * 0.75) ?? "30d";
};

type Metric = {
  key: string;
  title: string;
  unit: Unit;
  tone: ChartTone;
  // Whether less is better, for the change's tone.
  lower: boolean;
};

const METRICS: Metric[] = [
  { key: "p95", title: "p95 latency", unit: "ms", tone: "1", lower: true },
  {
    key: "error_rate",
    title: "Error rate",
    unit: "percent",
    tone: "4",
    lower: true
  },
  { key: "memory", title: "Memory", unit: "bytes", tone: "3", lower: false }
];

const mean = (line: Series["series"][number] | undefined): number | null => {
  const values = (line?.points ?? [])
    .map((p) => p[1])
    .filter((v): v is number => v != null);
  return values.length
    ? values.reduce((a, b) => a + b, 0) / values.length
    : null;
};

// The change from before to after, as words and a tone.
const change = (
  metric: Metric,
  now: number,
  was: number
): { text: string; tone: Tone; up: boolean } => {
  const diff = now - was;
  const up = diff > 0;
  const sign = up ? "+" : "−";
  const size =
    metric.unit === "percent"
      ? `${Math.abs(diff).toFixed(2)} pt`
      : formatValue(Math.abs(diff), metric.unit);
  let text = `${sign}${size}`;
  if (metric.key === "p95" && was > 0) {
    const share = Math.round((Math.abs(diff) / was) * 100);
    text += `, ${share}% ${up ? "slower" : "faster"}`;
  }
  const better = metric.lower ? !up : up;
  const tone: Tone =
    Math.abs(diff) < 1e-9 || !metric.lower ? "mute" : better ? "ok" : "bad";
  return { text, tone, up };
};

// This deployment's p95, error rate and memory beside the deployment before
// it, over a range around the time it went live.
export const BeforeAfter = ({
  d,
  previous,
  wentLive
}: {
  d: Deployment;
  previous: Deployment | null;
  wentLive: string;
}) => {
  const range = rangeAround(wentLive);
  const metrics = METRICS.map((m) => m.key).join(",");
  const now = useQuery(
    queries.historySeries({ scope: "deployment", id: d.id, metrics, range })
  );
  const was = useQuery({
    ...queries.historySeries({
      scope: "deployment",
      id: previous?.id ?? 0,
      metrics,
      range
    }),
    enabled: previous != null
  });
  return (
    <section className={card} aria-labelledby="h-before-after">
      <div className={cardHead}>
        <span id="h-before-after">Before and after</span>
        {now.data && (
          <span className="inline-flex items-center gap-1.5 text-xs font-normal text-ink-muted">
            <span
              className="size-2 rounded-full bg-accent"
              aria-hidden="true"
            />
            #{d.id} went live at the marker · {RANGE_WORDS[range]}
          </span>
        )}
      </div>
      <div className="p-4">
        <HistoryState query={now}>
          {(series) => (
            <div className="grid grid-cols-[repeat(auto-fit,minmax(min(260px,100%),1fr))] gap-6">
              {METRICS.map((m) => {
                const line = series.series.find((s) => s.metric === m.key);
                const before = was.data?.series.find((s) => s.metric === m.key);
                const after = mean(line);
                const earlier = mean(before);
                const lines: ChartSeries[] = [];
                if (before && previous)
                  lines.push({
                    key: `was-${m.key}`,
                    label: `#${previous.id}`,
                    unit: m.unit,
                    points: before.points,
                    tone: "faint",
                    dash: true
                  });
                if (line)
                  lines.push({
                    key: m.key,
                    label: `#${d.id}`,
                    unit: m.unit,
                    points: line.points,
                    tone: m.tone
                  });
                const delta =
                  after != null && earlier != null
                    ? change(m, after, earlier)
                    : null;
                return (
                  <div key={m.key} className="flex min-w-0 flex-col gap-2.5">
                    <Chart
                      title={m.title}
                      value={formatValue(after, m.unit)}
                      sub={
                        previous && earlier != null
                          ? `was ${formatValue(earlier, m.unit)} on #${previous.id}`
                          : previous
                            ? `nothing kept for #${previous.id}`
                            : "no deployment before it"
                      }
                      kind={m.key === "p95" ? "line" : "area"}
                      unit={m.unit}
                      series={lines}
                      deploys={series.deploys}
                      range={range}
                      from={series.from}
                      to={series.to}
                      height={90}
                      bare
                    />
                    {delta && (
                      <span className="self-start">
                        <Badge tone={delta.tone}>
                          <Icon name={delta.up ? "upload" : "download"} />
                          {delta.text}
                        </Badge>
                      </span>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </HistoryState>
      </div>
    </section>
  );
};
