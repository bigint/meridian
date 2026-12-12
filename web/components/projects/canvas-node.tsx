import { formatValue } from "@/components/charts/format";
import { Flag } from "@/components/flag";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { soft, type Tone } from "@/components/ui/tone";
import type { BoardCell, Deployment } from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { isBusy } from "@/lib/states";
import { pluralize } from "@/lib/text";
import {
  CARD_H,
  CARD_W,
  PILL_GAP,
  PILL_H,
  type Point,
  VOLUME_H
} from "./canvas-layout";
import { type ServiceSummary, serviceLook } from "./data";
import { serviceIcon } from "./service-parts";
import { groupByPlace, type Place, troubled } from "./where";

export type ServiceRow = {
  service: ServiceSummary;
  latest: Deployment | undefined;
  cells: BoardCell[];
};

// Past this many regions a card shows the first few and counts the rest.
const SHOWN_REGIONS = 3;

type Region = {
  place: Place;
  ids: string[];
  trouble: number;
  // On a deploy's way out: whether every server here runs its version.
  done: boolean | null;
};

// The version a deployment's image carries, as servers report it.
const tagOf = (image: string): string => {
  const name = image.split("@")[0] ?? image;
  const at = name.lastIndexOf(":");
  const tag = at < 0 ? "" : name.slice(at + 1);
  return tag.includes("/") ? "" : tag;
};

const regionsOf = (row: ServiceRow, places: Map<string, Place>): Region[] => {
  const { service, latest, cells } = row;
  const deploying = isBusy(service.status) && latest && isBusy(latest.status);
  const tag = deploying && latest.image ? tagOf(latest.image) : "";
  const byId = new Map(cells.map((c) => [c.server_id, c]));
  return (
    groupByPlace(
      cells.map((c) => c.server_id),
      places
    )
      .map(({ place, ids }) => {
        const here = ids.flatMap((id) => byId.get(id) ?? []);
        return {
          place,
          ids,
          trouble: here.filter(troubled).length,
          done: deploying
            ? Boolean(tag) && here.every((c) => c.versions.includes(tag))
            : null
        };
      })
      // A region with a server down first, then the most servers: with many
      // regions only the first few show.
      .sort(
        (a, b) =>
          Number(b.trouble > 0) - Number(a.trouble > 0) ||
          b.ids.length - a.ids.length ||
          a.place.name.localeCompare(b.place.name)
      )
  );
};

// One region: its flag, its name and how many of the service's servers are there.
const RegionChip = ({ region }: { region: Region }) => {
  const { place, ids, trouble, done } = region;
  return (
    <span
      className={cx(
        "inline-flex h-5 min-w-0 shrink items-center gap-1 rounded border px-1.5 font-mono text-[11px] leading-none text-ink-muted",
        done === true && "border-info-line text-info",
        done === false && "border-dashed border-line-strong",
        done === null && (trouble > 0 ? "border-warn-line" : "border-line")
      )}
    >
      {place.country && <Flag code={place.country} />}
      <span className="truncate">{place.name}</span>
      {ids.length > 1 && <span className="shrink-0">×{ids.length}</span>}
      {trouble > 0 && (
        <span
          className="size-1.5 shrink-0 rounded-full bg-warn"
          aria-hidden="true"
        />
      )}
    </span>
  );
};

const RegionChips = ({ regions }: { regions: Region[] }) => {
  if (regions.length === 0) {
    return <span className="text-[11px] text-ink-subtle">Nowhere yet</span>;
  }
  const shown =
    regions.length > SHOWN_REGIONS
      ? regions.slice(0, SHOWN_REGIONS - 1)
      : regions;
  const rest = regions.length - shown.length;
  return (
    <span className="flex min-w-0 items-center gap-1 overflow-hidden">
      {shown.map((r) => (
        <RegionChip key={r.place.key} region={r} />
      ))}
      {rest > 0 && (
        <span className="inline-flex h-5 shrink-0 items-center rounded border border-line px-1.5 font-mono text-[11px] text-ink-muted">
          +{rest}
        </span>
      )}
    </span>
  );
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
  mute: "bg-mute",
  accent: "bg-accent"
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
      large ? "h-5.5 px-2 text-xs" : "h-5 px-1.5 text-[11px]",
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
  selected,
  lifted,
  onPointerDown,
  onClick
}: {
  row: ServiceRow;
  at: Point;
  places: Map<string, Place>;
  selected: boolean;
  lifted: boolean;
  onPointerDown: (event: React.PointerEvent) => void;
  onClick: () => void;
}) => {
  const { service } = row;
  const regions = regionsOf(row, places);
  const volume = service.volume;
  const look = lookOf(service);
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
      <button
        type="button"
        data-canvas-item=""
        aria-pressed={selected}
        onPointerDown={onPointerDown}
        onClick={onClick}
        className={cx(
          "relative z-1 flex size-full cursor-pointer touch-none flex-col gap-1 rounded-lg border bg-canvas px-3 py-2.5 text-start transition-[border-color,box-shadow] duration-100 select-none",
          lifted && "cursor-grabbing shadow-lg",
          service.staged > 0
            ? "border-dashed border-ink-subtle"
            : "border-line hover:border-line-strong",
          selected && "outline-2 outline-offset-2 outline-ink"
        )}
      >
        <span className="flex w-full items-center gap-2">
          <Icon
            name={serviceIcon(service)}
            size={16}
            className="shrink-0 text-ink-muted"
          />
          <span className="min-w-0 flex-1 truncate text-sm font-semibold">
            {service.name}
          </span>
          <StatePill tone={look.tone} word={look.word} />
        </span>
        <span className="block w-full truncate text-xs text-ink-muted">
          {shortSource(service)}
        </span>
        <span className="mt-0.5 flex w-full">
          <RegionChips regions={regions} />
        </span>
      </button>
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
