"use client";

import { percent, useVars } from "@/components/charts/vars";
import { dotClass } from "@/components/ui/status";
import type { Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { ATTENTION, driftLook } from "@/lib/states";
import { pluralize } from "@/lib/text";
import { MID, RADIUS, SIZE } from "./sphere";

type WorldMap = components["schemas"]["WorldMap"];
type MapSite = components["schemas"]["MapSite"];

// Every place is named when there are this few; else only those that need
// attention, are being deployed to, or the hub.
const NAME_ALL = 10;

// A place's state as a word: deploying while a deploy goes out.
export const stateText = (site: MapSite): string => {
  return driftLook(site.deploying ? "deploying" : site.state).label;
};

type Label = {
  key: string;
  x: number;
  y: number;
  // Which side of its point it sits on.
  side: "left" | "right";
  // How far from the point, in the globe's units.
  gap: number;
  name: string;
  line: string;
  tone: Tone;
};

// A name card beside a point on the globe, like a map pin's. It repeats
// what the place's link says, so screen readers skip it.
export const LabelCard = ({ label }: { label: Label }) => {
  const ref = useVars<HTMLDivElement>({
    "--x": percent(
      (label.x + (label.side === "right" ? label.gap : -label.gap)) / SIZE
    ),
    "--y": percent(label.y / SIZE)
  });
  return (
    <div
      ref={ref}
      aria-hidden="true"
      className={cx(
        "pointer-events-none absolute top-(--y) left-(--x) flex -translate-y-1/2 flex-col gap-0.5 rounded-md border border-line bg-canvas/90 px-2 py-1.5 text-xs whitespace-nowrap shadow-sm",
        label.side === "left" && "-translate-x-full"
      )}
    >
      <span className="text-2xs font-semibold text-ink-muted">
        {label.name}
      </span>
      <span className="flex items-center gap-1.5 text-ink">
        <span className={dotClass(label.tone)} />
        {label.line}
      </span>
    </div>
  );
};

const needsLook = (site: MapSite) =>
  ATTENTION.has(site.state) || site.deploying;

// Names for the places in view, each beside its point where it covers no
// name placed before it; the hub, then places that need attention, go first.
export const placeLabels = (
  map: WorldMap,
  shown: { site: MapSite; x: number; y: number }[],
  hub: { x: number; y: number } | null,
  pixels: number
): Label[] => {
  const all = map.sites.length <= NAME_ALL;
  const wanted: Label[] = [];
  if (map.hub && hub) {
    wanted.push({
      key: "hub",
      ...hub,
      side: "right",
      gap: 14,
      name: map.hub.name,
      line: "Meridian hub",
      tone: "accent"
    });
  }
  const ranked = [...shown].sort(
    (a, b) => Number(needsLook(b.site)) - Number(needsLook(a.site))
  );
  for (const { site, x, y } of ranked) {
    if (!all && !needsLook(site)) continue;
    wanted.push({
      key: String(site.key),
      x,
      y,
      side: "right",
      gap: site.radius + 10,
      name: site.name,
      line: `${stateText(site)} · ${pluralize(site.servers_count, "server")}`,
      tone: driftLook(site.deploying ? "deploying" : site.state).tone
    });
  }

  // Boxes in the globe's units, from the card's rough size in pixels.
  const unit = pixels > 0 ? SIZE / pixels : 1;
  const placed: { left: number; top: number; right: number; bottom: number }[] =
    [];
  const out: Label[] = [];
  for (const label of wanted) {
    const width =
      (20 + 6.4 * Math.max(label.name.length, label.line.length + 2)) * unit;
    const height = 44 * unit;
    const sides: Label["side"][] =
      label.x > MID + RADIUS * 0.45 ? ["left", "right"] : ["right", "left"];
    for (const side of sides) {
      const left =
        side === "right" ? label.x + label.gap : label.x - label.gap - width;
      const box = {
        left,
        top: label.y - height / 2,
        right: left + width,
        bottom: label.y + height / 2
      };
      const clear = placed.every(
        (p) =>
          box.right <= p.left ||
          p.right <= box.left ||
          box.bottom <= p.top ||
          p.bottom <= box.top
      );
      if (clear) {
        placed.push(box);
        out.push({ ...label, side });
        break;
      }
    }
  }
  return out;
};
