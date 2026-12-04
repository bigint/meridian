import { formatBytes } from "@/components/charts/format";
import type { components } from "@/lib/api/schema";
import { pluralize } from "@/lib/text";

// What the live stats on a server's page show, worked out from the frames its
// agent streams on /live. Pure: components/live-stats.tsx draws it.

export const WINDOW = 120; // frames kept for the averages and sparklines
const PAUSED_AFTER = 5_000; // ms without a frame
export const HINT_AFTER = 15_000; // ms without ever getting one

export type Host = components["schemas"]["LiveHost"];
type ContainerStats = components["schemas"]["LiveContainerStats"];
export type Frame = components["schemas"]["LiveStats"];

type Level = "warn" | "bad" | null;

// Bytes per second: 14.7 B/s, 1.2 KB/s, 3.0 MB/s.
const formatRate = (bytes: number): string => {
  if (bytes === 0) return "0 B/s";
  if (bytes < 1024) return `${bytes.toFixed(1)} B/s`;
  return `${formatBytes(bytes)}/s`;
};

const percent = (value: number) => `${value.toFixed(1)}%`;
const share = (part: number | undefined, whole: number | undefined) =>
  whole && whole > 0 ? ((part ?? 0) / whole) * 100 : null;
const ofCores = (host: Host) =>
  host.cores ? `of ${pluralize(host.cores, "core")}` : "";

const level = (percentage: number | null): Level => {
  if (percentage == null) return null;
  return percentage >= 90 ? "bad" : percentage >= 75 ? "warn" : null;
};

type Metric = {
  value: (host: Host) => number | null;
  // How full the value makes it, in percent; null when it already is one.
  share: ((host: Host) => number | null) | null;
  format: (value: number) => string;
  caption: (host: Host) => string;
  // The most the value can be, for the sparkline's scale.
  capacity: (host: Host) => number | undefined;
};

// Memory and disk: bytes used out of a total.
const bytesUsed = (
  used: "memory_used" | "disk_used",
  total: "memory_total" | "disk_total"
): Metric => ({
  value: (host) => host[used] ?? null,
  share: (host) => share(host[used], host[total]),
  format: formatBytes,
  caption: (host) => (host[total] ? `of ${formatBytes(host[total])}` : ""),
  capacity: (host) => host[total]
});

const METRICS = {
  cpu: {
    value: (host) => share(host.cpu_cores, host.cores),
    share: null,
    format: percent,
    caption: ofCores,
    capacity: () => 100
  },
  memory: bytesUsed("memory_used", "memory_total"),
  load: {
    value: (host) => host.load1 ?? null,
    share: (host) => share(host.load1, host.cores),
    format: (value) => value.toFixed(2),
    caption: ofCores,
    capacity: (host) => host.cores
  },
  disk: bytesUsed("disk_used", "disk_total")
} satisfies Record<string, Metric>;

export type MetricName = keyof typeof METRICS;

type TileView = {
  value: string;
  capacity: string;
  share: string;
  range: string;
  level: Level;
};

const EMPTY_TILE: TileView = {
  value: "—",
  capacity: "",
  share: "",
  range: "avg — · peak —",
  level: null
};

// One host tile, from the latest host and the window of host frames before
// it (latest included).
export const tile = (
  name: MetricName,
  host: Host | null | undefined,
  window: Host[]
): TileView => {
  const metric: Metric = METRICS[name];
  const current = host ? metric.value(host) : null;
  if (!host || current == null) return EMPTY_TILE;

  const series = window
    .map(metric.value)
    .filter((value): value is number => value != null);
  const average = series.reduce((sum, value) => sum + value, 0) / series.length;
  const peak = Math.max(...series);
  const used = metric.share ? metric.share(host) : current;
  return {
    value: metric.format(current),
    capacity: metric.caption(host),
    // The space lives in here, not between the spans, where it would slide
    // as the value changes width.
    share: metric.share && used != null ? ` ${percent(used)}` : "",
    range: `avg ${metric.format(average)} · peak ${metric.format(peak)}`,
    level: level(used)
  };
};

// A tile's sparkline: each frame's value, newest on the right, against a
// scale that tops out at 20% above the window's peak but never below a
// tenth of capacity, so an idle machine reads as idle, not as a mountain
// range.
export const spark = (
  name: MetricName,
  host: Host | null | undefined,
  window: Host[]
): { points: number[]; top: number } => {
  const metric: Metric = METRICS[name];
  const points =
    host && metric.value(host) != null
      ? window.map(metric.value).filter((v): v is number => v != null)
      : [];
  const top = Math.max(
    Math.max(0, ...points) * 1.2,
    ((host && metric.capacity(host)) || 0) * 0.1,
    Number.EPSILON
  );
  return { points, top };
};

type ContainerView = {
  cpu: string;
  cpuTooltip?: string;
  cpuShare: number | null;
  memory: string;
  memoryTooltip?: string;
  memoryShare: number | null;
  rx: string;
  tx: string;
};

const EMPTY_CONTAINER: ContainerView = {
  cpu: "—",
  cpuShare: null,
  memory: "—",
  memoryShare: null,
  rx: "—",
  tx: "—"
};

// One running container's cells. Without the host's core count, CPU is
// shown against one core.
export const container = (
  stats: ContainerStats | undefined,
  host: Host | null | undefined
): ContainerView => {
  if (!stats) return EMPTY_CONTAINER;
  const {
    cpu_cores = 0,
    memory_used = 0,
    memory_limit = 0,
    net_rx = 0,
    net_tx = 0
  } = stats;
  const cpu = share(cpu_cores, host?.cores || 1) ?? 0;
  return {
    cpu: percent(cpu),
    cpuTooltip: `${cpu_cores.toFixed(3)} cores${host ? "" : " (host cores unknown, shown against one)"}`,
    cpuShare: cpu,
    memory: formatBytes(memory_used),
    memoryTooltip: memory_limit ? `of ${formatBytes(memory_limit)}` : undefined,
    memoryShare: share(memory_used, memory_limit),
    rx: formatRate(net_rx),
    tx: formatRate(net_tx)
  };
};

type Status = "connecting" | "live" | "paused";

export const STATUS: Record<Status, string> = {
  connecting: "Connecting…",
  live: "Live",
  paused: "Paused: the agent stopped sending"
};

export const status = (lastFrameAt: number | null, now: number): Status => {
  if (lastFrameAt == null) return "connecting";
  return now - lastFrameAt > PAUSED_AFTER ? "paused" : "live";
};
