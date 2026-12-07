import { formatValue } from "@/components/charts/format";
import type { HistoryLine } from "@/components/charts/history";
import { Icon, type IconName } from "@/components/icon";
import { nowOf } from "@/components/service/window";
import { StatusDot } from "@/components/ui/status";
import { NoValue } from "@/components/ui/text";
import { cx } from "@/lib/cx";
import { isBusy } from "@/lib/states";
import type { ServiceSummary } from "./data";
import { serviceLook } from "./data";

// Where a service comes from, in one line: the image, or the repository,
// branch and root directory.
export const sourceLine = (src: ServiceSummary["source"]): string => {
  if (src.kind === "image") return src.image ?? "";
  const root = src.root_dir && src.root_dir !== "/" ? ` · ${src.root_dir}` : "";
  return `${src.repo} · ${src.branch}${root}`;
};

// The picture a service wears: a database for one with a volume, else its
// source's.
export const serviceIcon = (service: ServiceSummary): IconName => {
  if (service.volume) return "database";
  return service.source.kind === "image" ? "image" : "repo";
};

// Its private name, which every service of its project reaches it at.
export const privateAddress = (service: ServiceSummary): string => {
  return `${service.name}.meridian.internal:${service.port}`;
};

// A commit or image version cut to 7, with the whole of it as a tooltip
// the keyboard reaches too.
export const ShortSha = ({ sha }: { sha: string }) => {
  return (
    // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the full version
    <code data-tooltip={sha} tabIndex={0}>
      {sha.slice(0, 7)}
    </code>
  );
};

// A service's state where only a mark fits: a spinning one while it
// deploys, else a dot. Both say the state's word to screen readers.
export const StateMark = ({ service }: { service: ServiceSummary }) => {
  const look = serviceLook(service.status);
  if (isBusy(service.status)) {
    return (
      <span
        role="img"
        aria-label={look.word}
        data-tooltip={look.word}
        className="inline-flex text-info"
      >
        <Icon name="spinner" size={14} className="motion-safe:animate-spin" />
      </span>
    );
  }
  return <StatusDot tone={look.tone} label={look.word} />;
};

// A service's lines, or null while history is loading or unavailable: the
// page says once why it has none.
export type Spark = Record<
  "cpu" | "memory" | "requests",
  HistoryLine | undefined
>;

export const FIGURES = [
  ["CPU", "cpu", "cores"],
  ["Memory", "memory", "bytes"],
  ["Requests", "requests", "req/min"]
] as const;

// A figure now: its line's newest complete step, in its unit. A service
// that serves no HTTP has no requests line.
export const Figure = ({
  line,
  unit,
  step,
  className
}: {
  line: HistoryLine | undefined;
  unit: (typeof FIGURES)[number][2];
  step: number | undefined;
  className?: string;
}) => {
  if (!line) {
    return unit === "req/min" ? (
      <span className={cx("text-ink-muted", className)}>No HTTP</span>
    ) : (
      <NoValue />
    );
  }
  return (
    <span className={className}>
      {formatValue(step != null ? nowOf(line.points, step) : null, unit)}
    </span>
  );
};
