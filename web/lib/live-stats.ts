// What the live stats on a server's page show, worked out from the frames its
// agent streams on /live. Pure: components/live-stats.tsx draws it.

export const WINDOW = 120; // frames kept for the averages and sparklines
const PAUSED_AFTER = 5_000; // ms without a frame
export const HINT_AFTER = 15_000; // ms without ever getting one
const WIDTH = 120,
  HEIGHT = 32; // the sparkline's viewBox

export type Host = {
  cpu_cores?: number;
  cores?: number;
  memory_used?: number;
  memory_total?: number;
  load1?: number;
  disk_used?: number;
  disk_total?: number;
};

type ContainerStats = {
  id: string;
  cpu_cores?: number;
  memory_used?: number;
  memory_limit?: number;
  net_rx?: number;
  net_tx?: number;
};

export type Frame = { host?: Host | null; containers?: ContainerStats[] };

type Level = "warn" | "bad" | null;

const UNITS = ["B", "KB", "MB", "GB", "TB"];

// Bytes in binary units: 512 B, 3.4 MB.
export function formatBytes(bytes: number): string {
  let value = bytes,
    unit = 0;
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024;
    unit++;
  }
  return unit === 0
    ? `${Math.round(value)} B`
    : `${value.toFixed(1)} ${UNITS[unit]}`;
}

// Bytes per second: 14.7 B/s, 1.2 KB/s, 3.0 MB/s.
export function formatRate(bytes: number): string {
  if (bytes === 0) return "0 B/s";
  if (bytes < 1024) return `${bytes.toFixed(1)} B/s`;
  return `${formatBytes(bytes)}/s`;
}

const percent = (value: number) => `${value.toFixed(1)}%`;
const share = (part: number | undefined, whole: number | undefined) =>
  whole && whole > 0 ? ((part ?? 0) / whole) * 100 : null;
const plural = (count: number, word: string) =>
  `${count} ${word}${count === 1 ? "" : "s"}`;
const ofCores = (host: Host) =>
  host.cores ? `of ${plural(host.cores, "core")}` : "";

export function level(percentage: number | null): Level {
  if (percentage == null) return null;
  return percentage >= 90 ? "bad" : percentage >= 75 ? "warn" : null;
}

type Metric = {
  value: (host: Host) => number | null;
  // The most the value can be, so the sparkline doesn't exaggerate noise.
  capacity: (host: Host) => number | undefined;
  // How full the value makes it, in percent; null when it already is one.
  share: ((host: Host) => number | null) | null;
  format: (value: number) => string;
  caption: (host: Host) => string;
};

// Memory and disk: bytes used out of a total.
const bytesUsed = (
  used: "memory_used" | "disk_used",
  total: "memory_total" | "disk_total"
): Metric => ({
  value: (host) => host[used] ?? null,
  capacity: (host) => host[total],
  share: (host) => share(host[used], host[total]),
  format: formatBytes,
  caption: (host) => (host[total] ? `of ${formatBytes(host[total])}` : "")
});

const METRICS = {
  cpu: {
    value: (host) => share(host.cpu_cores, host.cores),
    capacity: () => 100,
    share: null,
    format: percent,
    caption: ofCores
  },
  memory: bytesUsed("memory_used", "memory_total"),
  load: {
    value: (host) => host.load1 ?? null,
    capacity: (host) => host.cores,
    share: (host) => share(host.load1, host.cores),
    format: (value) => value.toFixed(2),
    caption: ofCores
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
  trace: string;
  area: string;
};

export const EMPTY_TILE: TileView = {
  value: "—",
  capacity: "",
  share: "",
  range: "avg — · peak —",
  level: null,
  trace: "",
  area: ""
};

// One host tile, from the latest host and the window of host frames before
// it (latest included).
export function tile(
  name: MetricName,
  host: Host | null | undefined,
  window: Host[]
): TileView {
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
    level: level(used),
    ...sparkline(series, metric.capacity(host))
  };
}

// Newest on the right, so the line grows in from the edge. The scale tops
// out at 20% above the window's peak, but never below a tenth of capacity:
// an idle machine reads as idle, not as a mountain range.
export function sparkline(
  series: number[],
  capacity: number | undefined
): { trace: string; area: string } {
  if (series.length < 2) return { trace: "", area: "" };

  const top = Math.max(
    Math.max(...series) * 1.2,
    (capacity || 0) * 0.1,
    Number.EPSILON
  );
  const x = (index: number) =>
    ((WINDOW - series.length + index) / (WINDOW - 1)) * WIDTH;
  const y = (value: number) =>
    HEIGHT - 1 - (Math.min(value, top) / top) * (HEIGHT - 3);
  const points = series.map(
    (value, index) => `${x(index).toFixed(2)} ${y(value).toFixed(2)}`
  );
  const trace = `M${points.join(" L")}`;
  return {
    trace,
    area: `${trace} L${x(series.length - 1).toFixed(2)} ${HEIGHT} L${x(0).toFixed(2)} ${HEIGHT} Z`
  };
}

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

export const EMPTY_CONTAINER: ContainerView = {
  cpu: "—",
  cpuShare: null,
  memory: "—",
  memoryShare: null,
  rx: "—",
  tx: "—"
};

// One running container's cells. Without the host's core count, CPU is
// shown against one core.
export function container(
  stats: ContainerStats | undefined,
  host: Host | null | undefined
): ContainerView {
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
}

type Status = "connecting" | "live" | "paused";

export const STATUS: Record<Status, string> = {
  connecting: "Connecting…",
  live: "Live",
  paused: "Paused: the agent stopped sending"
};

export function status(lastFrameAt: number | null, now: number): Status {
  if (lastFrameAt == null) return "connecting";
  return now - lastFrameAt > PAUSED_AFTER ? "paused" : "live";
}
