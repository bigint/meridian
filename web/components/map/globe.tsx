"use client";

import { geoDistance, geoOrthographic, geoPath } from "d3-geo";
import {
  type KeyboardEvent,
  type PointerEvent,
  useEffect,
  useMemo,
  useRef,
  useState
} from "react";
import { percent, useVars } from "@/components/charts/vars";
import { Icon, type IconName } from "@/components/icon";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { LABELS } from "@/lib/drift";
import { pluralize } from "@/lib/text";
import {
  type Center,
  MID,
  RAD,
  RADIUS,
  SIZE,
  SphereBack,
  useLand
} from "./sphere";

export type WorldMap = components["schemas"]["WorldMap"];
type MapSite = components["schemas"]["MapSite"];
type GeoPoint = components["schemas"]["GeoPoint"];

// How far the globe may tip towards a pole, in degrees.
const TILT = 75;
// Degrees per millisecond while it turns by itself.
const SPIN = 0.004;
// Degrees an arrow key turns it.
const NUDGE = 10;
// Pixels a press may move and still be a click.
const CLICK_SLOP = 4;
// How long a fling keeps going: its speed is kept this much per 16ms.
const FRICTION = 0.92;
// Every place is named when there are this few; else only those that need
// attention, are being deployed to, or the hub.
const NAME_ALL = 10;

const ATTENTION = new Set(["missing", "drifted", "stray", "stale"]);

// Where the globe first faces: the middle of every place and the hub.
const centerOf = (points: GeoPoint[]): Center => {
  let x = 0;
  let y = 0;
  let z = 0;
  for (const p of points) {
    x += Math.cos(p.lat * RAD) * Math.cos(p.lng * RAD);
    y += Math.cos(p.lat * RAD) * Math.sin(p.lng * RAD);
    z += Math.sin(p.lat * RAD);
  }
  const length = Math.hypot(x, y, z);
  if (length < 1e-6) {
    return { lng: points[0]?.lng ?? 10, lat: clampLat(points[0]?.lat ?? 25) };
  }
  return {
    lng: Math.atan2(y, x) / RAD,
    lat: clampLat(Math.asin(z / length) / RAD)
  };
};

const clampLat = (lat: number) => Math.min(TILT, Math.max(-TILT, lat));
const wrapLng = (lng: number) => ((((lng + 180) % 360) + 360) % 360) - 180;

const siteTitle = (site: MapSite): string => {
  return `${site.name}: ${pluralize(site.servers_count, "server")}, ${stateText(site).toLowerCase()}`;
};

const stateText = (site: MapSite): string => {
  return site.deploying ? "Deploying" : (LABELS[site.state] ?? site.state);
};

// Several servers: how many. One: its state's icon, or an arrow while a
// deploy goes out.
const SiteMark = ({ site }: { site: MapSite }) => {
  if (site.servers_count > 1) {
    return (
      <text dy="0.35em" fontSize={10}>
        {site.servers_count}
      </text>
    );
  }
  const state =
    site.deploying && site.state === "in_sync" ? "deploying" : site.state;
  return (
    <g transform="translate(-5 -5)">
      <Icon name={state as IconName} size={10} />
    </g>
  );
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
  tone: string;
};

// A name card beside a point on the globe, like a map pin's.
const LabelCard = ({ label }: { label: Label }) => {
  const ref = useVars<HTMLDivElement>({
    "--x": percent(
      (label.x + (label.side === "right" ? label.gap : -label.gap)) / SIZE
    ),
    "--y": percent(label.y / SIZE)
  });
  return (
    <div
      ref={ref}
      className={cx(
        "pointer-events-none absolute top-(--y) left-(--x) flex -translate-y-1/2 flex-col gap-0.5 rounded-md border border-line bg-canvas/90 px-2 py-1.5 text-xs whitespace-nowrap shadow-sm",
        label.side === "left" && "-translate-x-full"
      )}
    >
      <span className="text-[0.6875rem] font-semibold text-ink-muted">
        {label.name}
      </span>
      <span className="flex items-center gap-1.5 text-ink">
        <span
          className={cx("size-1.5 shrink-0 rounded-full", label.tone)}
          aria-hidden="true"
        ></span>
        {label.line}
      </span>
    </div>
  );
};

const TONES: Record<string, string> = {
  in_sync: "bg-ok",
  drifted: "bg-warn",
  missing: "bg-bad",
  stray: "bg-info",
  deploying: "bg-info"
};

// Names for the places in view, each beside its point where it covers no
// name placed before it; the hub, then places that need attention, go first.
const placeLabels = (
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
      tone: "bg-accent"
    });
  }
  const ranked = [...shown].sort(
    (a, b) =>
      Number(ATTENTION.has(b.site.state) || b.site.deploying) -
      Number(ATTENTION.has(a.site.state) || a.site.deploying)
  );
  for (const { site, x, y } of ranked) {
    if (!all && !ATTENTION.has(site.state) && !site.deploying) continue;
    wanted.push({
      key: String(site.key),
      x,
      y,
      side: "right",
      gap: site.radius + 10,
      name: site.name,
      line: `${stateText(site)} · ${pluralize(site.servers_count, "server")}`,
      tone: TONES[site.deploying ? "deploying" : site.state] ?? "bg-mute"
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

// The fleet on a globe: land as dots, every place where its servers are,
// lines between places that run the same app, and the hub's flows. Drag it,
// or use the arrow keys, to turn it; until then it turns slowly by itself,
// unless the system asks for less motion.
export const Globe = ({ map }: { map: WorldMap }) => {
  const stage = useRef<HTMLDivElement>(null);
  const [center, setCenter] = useState<Center>(() =>
    centerOf([
      ...map.sites.map((s) => ({ lat: s.lat, lng: s.lng })),
      ...(map.hub ? [map.hub] : [])
    ])
  );
  const { canvas, pixels } = useLand(center);
  const [spinning, setSpinning] = useState(false);
  const drag = useRef<{
    id: number;
    x: number;
    y: number;
    from: Center;
    moved: boolean;
    last: { x: number; y: number; t: number };
    speed: { lng: number; lat: number };
  } | null>(null);
  const fling = useRef(0);
  const dragged = useRef(false);

  // Turns by itself only once mounted, and only when motion is welcome.
  useEffect(() => {
    setSpinning(!matchMedia("(prefers-reduced-motion: reduce)").matches);
  }, []);

  // The slow turn, paused while the globe is off screen.
  useEffect(() => {
    const el = stage.current;
    if (!spinning || !el) return;
    let onScreen = true;
    const seen = new IntersectionObserver(([entry]) => {
      onScreen = entry?.isIntersecting ?? true;
    });
    seen.observe(el);
    let last = performance.now();
    let frame = 0;
    const tick = (now: number) => {
      const elapsed = Math.min(now - last, 64);
      last = now;
      if (onScreen) {
        setCenter((c) => ({ ...c, lng: wrapLng(c.lng - elapsed * SPIN) }));
      }
      frame = requestAnimationFrame(tick);
    };
    frame = requestAnimationFrame(tick);
    return () => {
      cancelAnimationFrame(frame);
      seen.disconnect();
    };
  }, [spinning]);

  useEffect(() => () => cancelAnimationFrame(fling.current), []);

  const projection = useMemo(
    () =>
      geoOrthographic()
        .scale(RADIUS)
        .translate([MID, MID])
        .rotate([-center.lng, -center.lat])
        .clipAngle(90)
        .precision(0.3),
    [center]
  );
  const path = geoPath(projection);
  const line = (from: GeoPoint, to: GeoPoint) =>
    path({
      type: "LineString",
      coordinates: [
        [from.lng, from.lat],
        [to.lng, to.lat]
      ]
    }) ?? undefined;
  const facing = (p: GeoPoint) =>
    geoDistance([p.lng, p.lat], [center.lng, center.lat]) < Math.PI / 2 - 0.02;
  const point = (p: GeoPoint) => {
    const [x, y] = projection([p.lng, p.lat]) ?? [MID, MID];
    return { x, y };
  };

  const shown = map.sites
    .filter(facing)
    .map((site) => ({ site, ...point(site) }));
  const hub = map.hub && facing(map.hub) ? point(map.hub) : null;
  const labels = placeLabels(map, shown, hub, pixels);

  // Degrees the globe turns for a pixel dragged at its current size.
  const perPixel = () => (pixels > 0 ? SIZE / pixels / RADIUS / RAD : 0.2);

  const stopMotion = () => {
    setSpinning(false);
    cancelAnimationFrame(fling.current);
  };

  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    stopMotion();
    dragged.current = false;
    const now = performance.now();
    drag.current = {
      id: event.pointerId,
      x: event.clientX,
      y: event.clientY,
      from: center,
      moved: false,
      last: { x: event.clientX, y: event.clientY, t: now },
      speed: { lng: 0, lat: 0 }
    };
  };

  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    if (!d || d.id !== event.pointerId) return;
    const dx = event.clientX - d.x;
    const dy = event.clientY - d.y;
    if (!d.moved && Math.hypot(dx, dy) < CLICK_SLOP) return;
    if (!d.moved) {
      d.moved = true;
      event.currentTarget.setPointerCapture(event.pointerId);
    }
    const k = perPixel();
    const now = performance.now();
    const dt = Math.max(now - d.last.t, 1);
    d.speed = {
      lng: (-(event.clientX - d.last.x) * k) / dt,
      lat: ((event.clientY - d.last.y) * k) / dt
    };
    d.last = { x: event.clientX, y: event.clientY, t: now };
    setCenter({
      lng: wrapLng(d.from.lng - dx * k),
      lat: clampLat(d.from.lat + dy * k)
    });
  };

  const onPointerUp = (event: PointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    if (!d || d.id !== event.pointerId) return;
    drag.current = null;
    if (!d.moved) return;
    dragged.current = true;
    if (performance.now() - d.last.t > 80) return;
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    let speed = d.speed;
    let last = performance.now();
    const glide = (now: number) => {
      const dt = Math.min(now - last, 64);
      last = now;
      setCenter((c) => ({
        lng: wrapLng(c.lng + speed.lng * dt),
        lat: clampLat(c.lat + speed.lat * dt)
      }));
      const keep = FRICTION ** (dt / 16);
      speed = { lng: speed.lng * keep, lat: speed.lat * keep };
      if (Math.hypot(speed.lng, speed.lat) > 0.0005) {
        fling.current = requestAnimationFrame(glide);
      }
    };
    fling.current = requestAnimationFrame(glide);
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const turn: Record<string, [number, number]> = {
      ArrowLeft: [-NUDGE, 0],
      ArrowRight: [NUDGE, 0],
      ArrowUp: [0, NUDGE],
      ArrowDown: [0, -NUDGE]
    };
    const by = turn[event.key];
    if (!by || event.target !== event.currentTarget) return;
    event.preventDefault();
    stopMotion();
    setCenter((c) => ({
      lng: wrapLng(c.lng + by[0]),
      lat: clampLat(c.lat + by[1])
    }));
  };

  return (
    // biome-ignore lint/a11y/noNoninteractiveElementInteractions: the globe turns by drag and by arrow keys; its places are links inside it
    <div
      ref={stage}
      role="application"
      aria-roledescription="globe"
      aria-label="Servers on a globe. Drag, or use the arrow keys, to turn it."
      // biome-ignore lint/a11y/noNoninteractiveTabindex: arrow keys turn the globe once it has focus
      tabIndex={0}
      className="relative mx-auto aspect-square w-full max-w-150 cursor-grab touch-pan-y select-none rounded-full focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-accent active:cursor-grabbing"
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      onPointerEnter={(event) => {
        if (event.pointerType === "mouse") setSpinning(false);
      }}
      onClickCapture={(event) => {
        // A drag that ends on a place doesn't open it.
        if (dragged.current) {
          event.preventDefault();
          event.stopPropagation();
          dragged.current = false;
        }
      }}
      // A place is a link, which the browser would otherwise drag away.
      onDragStart={(event) => event.preventDefault()}
      onKeyDown={onKeyDown}
    >
      <SphereBack />
      <canvas ref={canvas} className="absolute inset-0 size-full text-accent" />
      <svg
        className="absolute inset-0 size-full overflow-visible"
        viewBox={`0 0 ${SIZE} ${SIZE}`}
        role="img"
        aria-labelledby="globe-title globe-desc"
      >
        <title id="globe-title">Servers on a globe</title>
        <desc id="globe-desc">
          {pluralize(map.sites.length, "place")},{" "}
          {pluralize(map.links.length, "shared-app link")}. The table below
          lists every place.
        </desc>
        <g data-map-links="">
          {map.links.map((link, i) => {
            const d = line(link.from, link.to);
            return d ? (
              <path
                // biome-ignore lint/suspicious/noArrayIndexKey: the links are redrawn whole on each read, never reordered
                key={i}
                d={d}
                strokeWidth={link.weight}
                data-tooltip={link.title}
              />
            ) : null;
          })}
        </g>
        {map.hub && (
          <>
            <g>
              {map.flows.map((flow, i) => {
                const d = line(flow.from, flow.to);
                return d ? (
                  <path
                    // biome-ignore lint/suspicious/noArrayIndexKey: the flows are redrawn whole on each read, never reordered
                    key={i}
                    d={d}
                    data-flow={flow.kind}
                    data-live={flow.live ? "" : undefined}
                    data-tooltip={flow.title}
                  />
                ) : null;
              })}
            </g>
            {hub && (
              <g
                className="fill-accent"
                transform={`translate(${hub.x} ${hub.y})`}
                data-tooltip={`${map.hub.name}: Meridian hub`}
              >
                <rect x="-7" y="-7" width="14" height="14" rx="3" />
              </g>
            )}
          </>
        )}
        <g>
          {shown.map(({ site, x, y }) => (
            <a
              key={site.key}
              href={site.href}
              data-site=""
              data-state={site.state}
              data-deploying={site.deploying ? "" : undefined}
              data-tooltip={siteTitle(site)}
              aria-label={siteTitle(site)}
            >
              <g transform={`translate(${x} ${y})`}>
                <circle r={site.radius * 1.4} />
                <SiteMark site={site} />
              </g>
            </a>
          ))}
        </g>
      </svg>
      {labels.map((label) => (
        <LabelCard key={label.key} label={label} />
      ))}
    </div>
  );
};
