"use client";

import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { AXIS_LAT, AXIS_LNG, COUNT, LAND } from "./land";

// What every globe on the page shares: the sphere in a SIZE square, its glow,
// and the land drawn as dots on a canvas over it.

export type Center = { lng: number; lat: number };

export const SIZE = 1000;
export const MID = SIZE / 2;
export const RADIUS = 440;
export const RAD = Math.PI / 180;
// A land dot's radius facing us, in the globe's units; it shrinks towards
// the rim. A small globe wants bigger dots.
export const DOT = 1.9;
// How many shades of depth the dots come in.
const SHADES = 10;

// The land dots as unit vectors, x y z each, made from LAND once: the points
// of the Fibonacci spiral whose bits are set, turned onto its tilted axis.
let landDots: Float32Array | null = null;
const land = (): Float32Array => {
  if (landDots) return landDots;
  const bits = atob(LAND);
  const golden = Math.PI * (3 - Math.sqrt(5));
  const tilt = Math.PI / 2 - AXIS_LAT * RAD;
  const [cosTilt, sinTilt] = [Math.cos(tilt), Math.sin(tilt)];
  const [cosAxis, sinAxis] = [
    Math.cos(AXIS_LNG * RAD),
    Math.sin(AXIS_LNG * RAD)
  ];
  const out: number[] = [];
  for (let i = 0; i < COUNT; i++) {
    if (!((bits.charCodeAt(i >> 3) >> (i & 7)) & 1)) continue;
    const z = 1 - (2 * i + 1) / COUNT;
    const r = Math.sqrt(1 - z * z);
    const x = r * Math.cos(i * golden);
    const y = r * Math.sin(i * golden);
    const tx = x * cosTilt + z * sinTilt;
    const tz = -x * sinTilt + z * cosTilt;
    out.push(tx * cosAxis - y * sinAxis, tx * sinAxis + y * cosAxis, tz);
  }
  landDots = new Float32Array(out);
  return landDots;
};

// The land as seen from above center, as an orthographic projection with
// d3-geo's rotate([-lng, -lat]) would draw it: the near side only, smaller,
// flatter and fainter towards the rim, so the dots never crowd into stripes
// there. The dots take the canvas's text colour.
const drawLand = (canvas: HTMLCanvasElement, center: Center, size: number) => {
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  const scale = canvas.width / SIZE;
  ctx.setTransform(1, 0, 0, 1, 0, 0);
  ctx.clearRect(0, 0, canvas.width, canvas.height);
  ctx.setTransform(scale, 0, 0, scale, 0, 0);
  ctx.fillStyle = getComputedStyle(canvas).color;

  const cosLng = Math.cos(center.lng * RAD);
  const sinLng = Math.sin(center.lng * RAD);
  const cosLat = Math.cos(center.lat * RAD);
  const sinLat = Math.sin(center.lat * RAD);
  const shades = Array.from({ length: SHADES }, () => new Path2D());
  const dots = land();
  for (let i = 0; i < dots.length; i += 3) {
    const x = dots[i] ?? 0;
    const y = dots[i + 1] ?? 0;
    const z = dots[i + 2] ?? 0;
    const a = x * cosLng + y * sinLng;
    const depth = a * cosLat + z * sinLat;
    if (depth <= 0.06) continue;
    const sx = MID + RADIUS * (y * cosLng - x * sinLng);
    const sy = MID - RADIUS * (z * cosLat - a * sinLat);
    // Foreshortened: a dot flattens towards the rim as the sphere turns away.
    const dot = size * (0.55 + 0.45 * Math.sqrt(depth));
    const out = Math.atan2(sy - MID, sx - MID);
    const shade = shades[Math.min(SHADES - 1, Math.floor(depth * SHADES))];
    shade?.moveTo(
      sx + dot * depth * Math.cos(out),
      sy + dot * depth * Math.sin(out)
    );
    shade?.ellipse(sx, sy, dot * depth, dot, out, 0, 2 * Math.PI);
  }
  shades.forEach((shade, i) => {
    ctx.globalAlpha = 0.04 + 0.85 * ((i + 0.5) / SHADES) ** 1.8;
    ctx.fill(shade);
  });
  ctx.globalAlpha = 1;
};

// A canvas of land facing center, kept sharp at its size in device pixels
// and redrawn when the theme changes its colour. Gives the canvas's ref and
// its width in CSS pixels, 0 until measured.
export const useLand = (center: Center, dot = DOT) => {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [pixels, setPixels] = useState(0);
  const [theme, setTheme] = useState(0);

  useEffect(() => {
    const el = canvas.current;
    if (!el) return;
    const resize = () => {
      const width = el.getBoundingClientRect().width;
      const size = Math.max(
        1,
        Math.round(width * (window.devicePixelRatio || 1))
      );
      if (el.width !== size) {
        el.width = size;
        el.height = size;
      }
      setPixels(width);
    };
    resize();
    const watch = new ResizeObserver(resize);
    watch.observe(el);
    return () => watch.disconnect();
  }, []);

  useEffect(() => {
    const changed = () => setTheme((n) => n + 1);
    const watch = new MutationObserver(changed);
    watch.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"]
    });
    const scheme = matchMedia("(prefers-color-scheme: dark)");
    scheme.addEventListener("change", changed);
    return () => {
      watch.disconnect();
      scheme.removeEventListener("change", changed);
    };
  }, []);

  // biome-ignore lint/correctness/useExhaustiveDependencies: a new size or theme is what redraws it
  useLayoutEffect(() => {
    if (canvas.current) drawLand(canvas.current, center, dot);
  }, [center.lng, center.lat, dot, pixels, theme]);

  return { canvas, pixels };
};

// The sphere and the glow around it, behind the land.
export const SphereBack = () => {
  const glow = useId();
  return (
    <svg
      className="absolute inset-0 size-full overflow-visible"
      viewBox={`0 0 ${SIZE} ${SIZE}`}
      aria-hidden="true"
    >
      <defs>
        <radialGradient id={glow} data-globe-glow="">
          <stop offset="0.82" stopOpacity="0.22" />
          <stop offset="1" stopOpacity="0" />
        </radialGradient>
      </defs>
      <circle cx={MID} cy={MID} r={RADIUS * 1.16} fill={`url(#${glow})`} />
      <circle cx={MID} cy={MID} r={RADIUS} data-globe-sphere="" />
    </svg>
  );
};
