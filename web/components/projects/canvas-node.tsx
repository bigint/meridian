import { formatValue } from "@/components/charts/format";
import { Icon, type IconName } from "@/components/icon";
import { Link } from "@/components/link";
import { soft, type Tone } from "@/components/ui/tone";
import type { BoardCell, BoardServer } from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { isBusy } from "@/lib/states";
import { pluralize } from "@/lib/text";
import {
  CARD_H,
  CARD_W,
  LAYER_H,
  layersOf,
  PILL_GAP,
  PILL_H,
  type Point,
  VOLUME_H
} from "./canvas-layout";
import { ServersGlobe } from "./canvas-servers";
import { type ServiceSummary, serviceLook } from "./data";
import type { Place } from "./where";

export type ServiceRow = {
  service: ServiceSummary;
  cells: BoardCell[];
};

const serviceIcon = (service: ServiceSummary): IconName => {
  if (service.volume) return "database";
  return service.source.kind === "image" ? "image" : "repo";
};

// What it runs from, in a few words.
export const shortSource = (service: ServiceSummary): string => {
  const src = service.source;
  if (src.kind === "image") {
    // redis:8-alpine, not registry.example.com/library/redis:8-alpine@sha256:…
    const name = (src.image ?? "").split("@")[0]?.split("/").at(-1) ?? "";
    return `Image · ${name}`;
  }
  const where =
    src.root_dir && src.root_dir !== "/"
      ? src.root_dir.replace(/^\//, "")
      : (src.repo ?? "");
  return [where, src.branch].filter(Boolean).join(" · ");
};

const DOT: Record<Tone, string> = {
  ok: "bg-ok",
  info: "bg-info",
  warn: "bg-warn",
  bad: "bg-bad",
  mute: "bg-mute"
};

// Its state, or its staged changes when it has some and is settled.
export const lookOf = (
  service: ServiceSummary
): { tone: Tone; word: string } => {
  if (service.staged > 0 && !isBusy(service.status)) {
    return { tone: "mute", word: pluralize(service.staged, "change") };
  }
  const look = serviceLook(service.status);
  return isBusy(service.status) ? { ...look, word: "Deploying" } : look;
};

export const StatePill = ({
  tone,
  word,
  large
}: {
  tone: Tone;
  word: string;
  large?: boolean;
}) => (
  <span
    className={cx(
      "inline-flex shrink-0 items-center gap-1 rounded",
      large ? "h-5.5 px-2 text-xs" : "h-5 px-1.5 text-2xs",
      soft[tone]
    )}
  >
    <span
      className={cx(
        "size-1.5 rounded-full",
        DOT[tone],
        tone === "info" && "motion-safe:animate-pulse"
      )}
      aria-hidden="true"
    />
    {word}
  </span>
);

/**
 * A service on the canvas: its domain above, its card, and its volume's tab
 * under it. at is the card's top left.
 */
export const CanvasNode = ({
  row,
  at,
  places,
  servers,
  selected,
  lifted,
  onPointerDown,
  onClick
}: {
  row: ServiceRow;
  at: Point;
  places: Map<string, Place>;
  servers: Map<string, BoardServer>;
  selected: boolean;
  lifted: boolean;
  onPointerDown: (event: React.PointerEvent) => void;
  onClick: () => void;
}) => {
  const { service } = row;
  const volume = service.volume;
  const look = lookOf(service);
  const layers = layersOf(row.cells.length, Boolean(volume));
  const edge =
    service.staged > 0 ? "border-dashed border-ink-subtle" : "border-line";
  return (
    <div
      className={cx("absolute", (lifted || selected) && "z-10")}
      style={{ left: at.x, top: at.y, width: CARD_W, height: CARD_H }}
    >
      {service.domain && (
        <a
          href={`https://${service.domain}`}
          target="_blank"
          rel="noreferrer"
          data-canvas-item=""
          className="absolute start-0 flex max-w-full items-center gap-1.5 text-xs text-ink-muted no-underline hover:text-ink"
          style={{ top: -PILL_GAP - PILL_H, height: PILL_H }}
        >
          <Icon name="external" size={12} className="shrink-0" />
          <span className="truncate">{service.domain}</span>
        </a>
      )}
      {Array.from({ length: layers }, (_, i) => layers - i).map((n) => (
        <span
          key={n}
          aria-hidden="true"
          className={cx("absolute h-6 rounded-lg border bg-canvas", edge)}
          style={{ insetInline: n * 6, bottom: -n * LAYER_H }}
        />
      ))}
      <button
        type="button"
        data-canvas-item=""
        aria-pressed={selected}
        onPointerDown={onPointerDown}
        onClick={onClick}
        className={cx(
          "relative z-1 flex size-full cursor-pointer touch-none flex-col gap-0.5 rounded-lg border bg-canvas px-3 py-2.5 text-start transition-[border-color,box-shadow] duration-100 select-none",
          lifted && "cursor-grabbing shadow-lg",
          edge,
          service.staged === 0 && "hover:border-line-strong",
          selected && "outline-2 outline-offset-2 outline-ink"
        )}
      >
        <span className="flex w-full items-center gap-2">
          <Icon
            name={serviceIcon(service)}
            className="shrink-0 text-ink-muted"
          />
          <span className="min-w-0 flex-1 truncate text-sm font-semibold">
            {service.name}
          </span>
          <StatePill tone={look.tone} word={look.word} />
        </span>
        <span
          className={cx(
            "flex h-5 w-full items-center text-xs text-ink-muted",
            row.cells.length > 0 && "pe-6"
          )}
        >
          <span className="truncate">{shortSource(service)}</span>
        </span>
      </button>
      {row.cells.length > 0 && (
        // Beside the card's button, not in it: a button can't hold one.
        <ServersGlobe
          serviceId={service.id}
          serviceName={service.name}
          cells={row.cells}
          places={places}
          servers={servers}
          className="absolute end-2 top-[33px] z-2"
        />
      )}
      {volume && (
        <Link
          href={`/services/${service.id}/volume`}
          data-canvas-item=""
          aria-label={`${service.name}'s volume at ${volume.path}`}
          className="absolute inset-x-2 flex items-center gap-1.5 rounded-b-md border border-t-0 border-line bg-raised px-2.5 text-xs text-ink-muted no-underline hover:text-ink"
          style={{ top: CARD_H, height: VOLUME_H }}
        >
          <Icon name="disk" size={14} className="shrink-0" />
          <span className="truncate font-mono">{volume.path}</span>
          <span className="ms-auto shrink-0 tabular-nums">
            {volume.used_bytes === null ? (
              <Icon
                name="spinner"
                size={12}
                className="motion-safe:animate-spin"
              />
            ) : (
              formatValue(volume.used_bytes, "bytes")
            )}
          </span>
        </Link>
      )}
    </div>
  );
};
