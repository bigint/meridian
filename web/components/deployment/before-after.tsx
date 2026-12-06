import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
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
import { CardHeader } from "@/components/ui/card";
import type { Tone } from "@/components/ui/tone";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { shortId } from "@/lib/uuid";
import { card } from "./summary";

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

type Line = Series["series"][number];

// One metric: this deployment's line over the one before it (dashed), its
// mean, and the change. The lines are worked out once per answer, so the
// chart's drawing, keyed on them, isn't done again on every render.
const Compared = ({
  metric: m,
  d,
  previous,
  line,
  before,
  series,
  range
}: {
  metric: Metric;
  d: Deployment;
  previous: Deployment | null;
  line: Line | undefined;
  before: Line | undefined;
  series: Series;
  range: Range;
}) => {
  const after = mean(line);
  const earlier = mean(before);
  const previousId = previous?.id;
  const lines = useMemo(() => {
    const out: ChartSeries[] = [];
    if (before && previousId != null)
      out.push({
        key: `was-${m.key}`,
        label: `#${shortId(previousId)}`,
        unit: m.unit,
        points: before.points,
        tone: "faint",
        dash: true
      });
    if (line)
      out.push({
        key: m.key,
        label: `#${shortId(d.id)}`,
        unit: m.unit,
        points: line.points,
        tone: m.tone
      });
    return out;
  }, [m, d.id, previousId, line, before]);
  const delta =
    after != null && earlier != null ? change(m, after, earlier) : null;
  return (
    <div className="flex min-w-0 flex-col gap-2.5">
      <Chart
        title={m.title}
        value={formatValue(after, m.unit)}
        sub={
          previous && earlier != null
            ? `was ${formatValue(earlier, m.unit)} on #${shortId(previous.id)}`
            : previous
              ? `nothing kept for #${shortId(previous.id)}`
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
};

// What Before and after reads: this deployment's lines and the previous
// one's, around when it went live; nothing until it has. The page waits for
// both, so the card doesn't grow and push the logs down when they land.
export const useBeforeAfterReads = (
  d: Deployment | undefined,
  previous: Deployment | null,
  wentLive: string | null
) => {
  const range = wentLive ? rangeAround(wentLive) : "1h";
  const metrics = METRICS.map((m) => m.key).join(",");
  const now = useQuery({
    ...queries.historySeries({
      scope: "deployment",
      id: d?.id ?? "",
      metrics,
      range
    }),
    enabled: d != null && wentLive != null
  });
  const was = useQuery({
    ...queries.historySeries({
      scope: "deployment",
      id: previous?.id ?? "",
      metrics,
      range
    }),
    enabled: wentLive != null && previous != null
  });
  return [now, was] as const;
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
  const [now, was] = useBeforeAfterReads(d, previous, wentLive);
  return (
    <section className={card} aria-labelledby="h-before-after">
      <CardHeader title="Before and after" id="h-before-after">
        {now.data && (
          <span className="inline-flex items-center gap-1.5 text-xs font-normal text-ink-muted">
            <span
              className="h-3 w-0 border-s border-dashed border-info"
              aria-hidden="true"
            />
            #{shortId(d.id)} went live at the marker · {RANGE_WORDS[range]}
          </span>
        )}
      </CardHeader>
      <div className="p-4">
        <HistoryState query={now}>
          {(series) => (
            <div className="grid grid-cols-auto-sm gap-6">
              {METRICS.map((m) => (
                <Compared
                  key={m.key}
                  metric={m}
                  d={d}
                  previous={previous}
                  line={series.series.find((s) => s.metric === m.key)}
                  before={was.data?.series.find((s) => s.metric === m.key)}
                  series={series}
                  range={range}
                />
              ))}
            </div>
          )}
        </HistoryState>
      </div>
    </section>
  );
};
