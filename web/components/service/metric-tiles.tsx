import { deltaOf, formatValue, type Unit } from "@/components/charts/format";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import { type Summary, type Tile, tileOf } from "./metric-series";
import { averagePerMinute, avgNote, type Window, WindowNote } from "./window";

// The six tiles over the range, each against the range before.
export const MetricTiles = ({
  summary,
  window
}: {
  summary: Summary;
  window: Window;
}) => {
  const requests = tileOf(summary, "requests");
  const errors = tileOf(summary, "error_rate");
  const p95 = tileOf(summary, "p95");
  const cpu = tileOf(summary, "cpu");
  const memory = tileOf(summary, "memory");
  const egress = tileOf(summary, "egress");
  const fivexx =
    requests?.value != null && errors?.value != null
      ? (requests.value * errors.value) / 100
      : null;
  // "the 24h before"; shortened, "the 14 days before".
  const prior = window.shortened
    ? window.label.replace(/^last /, "")
    : window.label;
  const before = (tile: Tile | undefined, unit: Unit) =>
    `${formatValue(tile?.previous, unit)} the ${prior} before`;
  // CPU and memory are means over the range; the charts below read now.
  const average = (tile: Tile | undefined, unit: Unit) =>
    `avg over the ${window.label} · ${before(tile, unit)}`;
  return (
    <div className="flex flex-col gap-2">
      <StatGrid label="Summary">
        <StatTile
          label="Requests"
          value={formatValue(
            averagePerMinute(requests?.value, window),
            "per_min"
          )}
          delta={deltaOf(requests?.value, requests?.previous, {
            unit: "count",
            relative: true
          })}
          spark={requests?.spark}
          note={avgNote(requests?.value, window)}
        />
        <StatTile
          label="Error rate"
          value={formatValue(errors?.value, "percent")}
          delta={deltaOf(errors?.value, errors?.previous, {
            unit: "percent",
            better: "down"
          })}
          spark={errors?.spark}
          tone="bad"
          note={
            fivexx != null
              ? `${formatValue(Math.round(fivexx), "count")} 5xx responses`
              : undefined
          }
        />
        <StatTile
          label="p95 latency"
          value={formatValue(p95?.value, "ms")}
          delta={deltaOf(p95?.value, p95?.previous, {
            unit: "ms",
            better: "down"
          })}
          spark={p95?.spark}
          tone="2"
          note={before(p95, "ms")}
        />
        <StatTile
          label="CPU"
          value={formatValue(cpu?.value, "cores")}
          delta={deltaOf(cpu?.value, cpu?.previous, { unit: "cores" })}
          spark={cpu?.spark}
          note={average(cpu, "cores")}
        />
        <StatTile
          label="Memory"
          value={formatValue(memory?.value, "bytes")}
          delta={deltaOf(memory?.value, memory?.previous, { unit: "bytes" })}
          spark={memory?.spark}
          tone="3"
          note={average(memory, "bytes")}
        />
        <StatTile
          label="Egress"
          value={formatValue(egress?.value, "bytes")}
          delta={deltaOf(egress?.value, egress?.previous, {
            unit: "bytes",
            relative: true
          })}
          spark={egress?.spark}
          tone="2"
          note="sent to clients"
        />
      </StatGrid>
      <WindowNote window={window} />
    </div>
  );
};
