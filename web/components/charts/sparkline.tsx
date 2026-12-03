import { cx } from "@/lib/cx";
import { type ChartTone, toneText } from "./format";

// A sparkline's point: a value, or a [time, value] pair as the history
// endpoints send them. Null is a gap.
export type SparkPoint = number | null | readonly (number | string | null)[];

const W = 120;
const H = 32;

const pointValue = (point: SparkPoint): number | null => {
  const v = Array.isArray(point) ? point[1] : point;
  return typeof v === "number" && Number.isFinite(v) ? v : null;
};

// sparkPaths draws values on the 120 by 32 box: the line, and the area under
// it. The scale runs from min (0) to max (the peak), the peak 2 units below
// the top. slots is how many points the box holds: fewer points sit at the
// right, so a filling window grows in from the edge.
const sparkPaths = (
  points: readonly SparkPoint[],
  { max, min = 0, slots }: { max?: number; min?: number; slots?: number } = {}
): { line: string; area: string } => {
  const values = points.map(pointValue);
  const n = values.length;
  const room = Math.max(slots ?? n, n);
  if (n < 2 && room < 2) return { line: "", area: "" };

  const peak = Math.max(min, ...values.filter((v): v is number => v != null));
  const top = max ?? peak;
  const span = top - min > 0 ? top - min : 1;
  const x = (i: number) => ((room - n + i) / (room - 1)) * W;
  const y = (v: number) => H - Math.min(Math.max((v - min) / span, 0), 1) * 30;

  let line = "";
  let area = "";
  let segment: number[] = [];
  const close = () => {
    const first = segment[0];
    const last = segment[segment.length - 1];
    if (segment.length === 1) line += "h0.01"; // a lone point: a dot
    if (first !== undefined && last !== undefined && segment.length > 1) {
      area += `${line.slice(line.lastIndexOf("M"))}L${x(last).toFixed(1)} ${H}L${x(first).toFixed(1)} ${H}Z`;
    }
    segment = [];
  };
  values.forEach((v, i) => {
    if (v == null) {
      close();
      return;
    }
    line += `${segment.length ? "L" : "M"}${x(i).toFixed(1)} ${y(v).toFixed(1)}`;
    segment.push(i);
  });
  close();
  return { line, area };
};

// A small trend line in a 120 by 32 box, stretched to its element. Its size
// comes from className (block w-full h-8 by default, a tile's).
export const Sparkline = ({
  points,
  tone = "1",
  max,
  min,
  slots,
  area = false,
  floor = false,
  label,
  className
}: {
  points: readonly SparkPoint[];
  tone?: ChartTone;
  // The top of the scale; the highest point when not given.
  max?: number;
  min?: number;
  // How many points a full line has; fewer sit at the right.
  slots?: number;
  // Shade the area under the line.
  area?: boolean;
  // A dotted floor along the bottom, the line's room before it fills.
  floor?: boolean;
  // What it shows, for screen readers; hidden from them without one.
  label?: string;
  // Size and layout only.
  className?: string;
}) => {
  const paths = sparkPaths(points, { max, min, slots });
  return (
    <svg
      className={cx(className ?? "block h-8 w-full", toneText[tone])}
      viewBox={`0 0 ${W} ${H}`}
      preserveAspectRatio="none"
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    >
      {floor && (
        <line data-chart="floor" x1="0" y1={H - 0.5} x2={W} y2={H - 0.5} />
      )}
      {area && paths.area && <path data-chart="area" d={paths.area} />}
      {paths.line && <path data-chart="line" d={paths.line} />}
    </svg>
  );
};
