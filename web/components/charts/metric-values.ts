import type { ChartKind, Plot } from "./draw";
import { formatValue, type Unit } from "./format";

type Drawn = Plot["drawn"][number];

export type Idle = { value?: string; legend?: Record<string, string> };

// Off the hover, the newest value it has.
const latestOf = (s: Drawn, times: readonly number[]) => {
  for (let i = times.length - 1; i >= 0; i--) {
    const v = s.values.get(times[i] ?? Number.NaN);
    if (v != null) return v;
  }
  return null;
};

// A card's title value and legend at the hovered time t, or off the hover.
// focus is undefined outside the replica view, null when no replica is picked.
export const readouts = (
  plot: Plot,
  t: number | null,
  o: {
    kind: ChartKind;
    unit: Unit;
    head?: string;
    suffix: string;
    idle?: Idle;
    focus?: string | null;
    // Series are peers (servers, services): the title keeps its own value.
    peers?: boolean;
  }
) => {
  const read = (s: Drawn) =>
    t == null ? latestOf(s, plot.times) : (s.values.get(t) ?? null);
  let value: string;
  if ((t == null || o.peers) && o.idle?.value) {
    value = o.idle.value;
  } else if (o.kind === "bars" || o.focus === null) {
    // Stacked bars and all replicas read as their sum.
    const at = t ?? plot.times.at(-1) ?? Number.NaN;
    const sum = plot.drawn.reduce((n, s) => n + (s.values.get(at) ?? 0), 0);
    value = formatValue(sum, o.unit);
  } else {
    const key = o.focus ?? o.head;
    const shown = plot.drawn.find((s) => s.key === key) ?? plot.drawn[0];
    value = `${formatValue(shown ? read(shown) : null, o.unit)}${o.suffix}`;
  }
  const legend =
    o.focus === undefined && plot.drawn.length > 1
      ? plot.drawn.map((s) => ({
          key: s.key,
          label: s.label,
          tone: s.tone,
          dash: s.dash,
          value:
            (t == null ? o.idle?.legend?.[s.key] : undefined) ??
            formatValue(read(s), o.unit)
        }))
      : [];
  return { value, legend };
};
