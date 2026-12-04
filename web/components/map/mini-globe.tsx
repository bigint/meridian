"use client";

import { geoDistance, geoOrthographic } from "d3-geo";
import { useEffect, useRef, useState } from "react";
import { cx } from "@/lib/cx";
import { type Center, MID, RADIUS, SIZE, SphereBack, useLand } from "./sphere";

// Bigger dots, for a globe a few hundred pixels across.
const DOT = 3.2;
// Where it faces with no point, and how far it tips towards a pole.
const REST: Center = { lng: 10, lat: 20 };
const TILT = 70;
// How long a turn to a new point takes, in ms.
const TURN = 700;

const ease = (t: number) => 1 - (1 - t) ** 3;

// The shortest way round from one longitude to another, in degrees.
const lngStep = (from: number, to: number) =>
  ((((to - from + 180) % 360) + 360) % 360) - 180;

// degrees reads a typed coordinate: null when blank or not a number.
export const degrees = (text: string): number | null => {
  if (text.trim() === "") return null;
  const n = Number(text);
  return Number.isFinite(n) ? n : null;
};

// A small globe that turns to face a latitude and longitude and marks it, as
// the hub is marked on the map. Nothing is marked without both, or out of
// range. It turns at once when the system asks for less motion. What it
// marks, "Hub" or "Server", names the spot for screen readers.
export const MiniGlobe = ({
  latitude,
  longitude,
  what,
  className
}: {
  latitude: number | null;
  longitude: number | null;
  what: string;
  // Layout only: width, margin.
  className?: string;
}) => {
  const placed =
    latitude !== null &&
    longitude !== null &&
    Math.abs(latitude) <= 90 &&
    Math.abs(longitude) <= 180;
  const label = placed
    ? `${what} at ${Math.abs(latitude).toFixed(2)} ${latitude < 0 ? "S" : "N"}, ${Math.abs(longitude).toFixed(2)} ${longitude < 0 ? "W" : "E"}`
    : `No ${what.toLowerCase()} location yet`;
  const target: Center = placed
    ? { lng: longitude, lat: Math.min(TILT, Math.max(-TILT, latitude)) }
    : REST;

  const [center, setCenter] = useState<Center>(target);
  const now = useRef(center);
  now.current = center;
  const { canvas } = useLand(center, DOT);

  // biome-ignore lint/correctness/useExhaustiveDependencies: the target's degrees are what start a turn
  useEffect(() => {
    const from = now.current;
    const dLng = lngStep(from.lng, target.lng);
    const dLat = target.lat - from.lat;
    if (Math.abs(dLng) < 0.01 && Math.abs(dLat) < 0.01) return;
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) {
      setCenter(target);
      return;
    }
    const start = performance.now();
    let frame = 0;
    const step = (time: number) => {
      const t = ease(Math.min(1, (time - start) / TURN));
      setCenter({ lng: from.lng + dLng * t, lat: from.lat + dLat * t });
      if (t < 1) frame = requestAnimationFrame(step);
    };
    frame = requestAnimationFrame(step);
    return () => cancelAnimationFrame(frame);
  }, [target.lng, target.lat]);

  let mark: { x: number; y: number } | null = null;
  if (placed) {
    const point: [number, number] = [longitude, latitude];
    if (geoDistance(point, [center.lng, center.lat]) < Math.PI / 2 - 0.02) {
      const [x, y] = geoOrthographic()
        .scale(RADIUS)
        .translate([MID, MID])
        .rotate([-center.lng, -center.lat])(point) ?? [MID, MID];
      mark = { x, y };
    }
  }

  return (
    <div
      role="img"
      aria-label={label}
      className={cx(
        "relative aspect-square w-full max-w-56 shrink-0",
        className
      )}
    >
      <SphereBack />
      <canvas ref={canvas} className="absolute inset-0 size-full text-accent" />
      <svg
        className="absolute inset-0 size-full overflow-visible"
        viewBox={`0 0 ${SIZE} ${SIZE}`}
        aria-hidden="true"
      >
        {mark && (
          <g transform={`translate(${mark.x} ${mark.y})`}>
            <circle r={RADIUS * 0.16} className="fill-accent/20" />
            <circle r={RADIUS * 0.08} className="fill-accent/30" />
            <rect
              x={-RADIUS * 0.045}
              y={-RADIUS * 0.045}
              width={RADIUS * 0.09}
              height={RADIUS * 0.09}
              rx={RADIUS * 0.02}
              className="fill-accent stroke-canvas"
              strokeWidth={RADIUS * 0.012}
            />
          </g>
        )}
      </svg>
    </div>
  );
};
