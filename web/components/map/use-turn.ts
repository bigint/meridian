"use client";

import {
  type KeyboardEvent,
  type PointerEvent,
  useEffect,
  useRef,
  useState
} from "react";
import { type Center, RAD, RADIUS, SIZE } from "./sphere";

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

export const clampLat = (lat: number) => Math.min(TILT, Math.max(-TILT, lat));
const wrapLng = (lng: number) => ((((lng + 180) % 360) + 360) % 360) - 180;

const reducedMotion = () =>
  matchMedia("(prefers-reduced-motion: reduce)").matches;

const TURN: Record<string, [number, number]> = {
  ArrowLeft: [-NUDGE, 0],
  ArrowRight: [NUDGE, 0],
  ArrowUp: [0, NUDGE],
  ArrowDown: [0, -NUDGE]
};

// useTurn is how a globe turns: slowly by itself once mounted, unless the
// system asks for less motion, and only while it is on screen; by drag, with
// a fling; and by the arrow keys. The slow turn stops for good the moment
// someone points at the globe, focuses it or a place on it, drags or
// presses a key, so nothing moves out from under them. Spread handlers on
// the element stage points at; dragged says the last press was a drag, not
// a click.
export const useTurn = (initial: () => Center) => {
  const stage = useRef<HTMLDivElement>(null);
  const [center, setCenter] = useState<Center>(initial);
  const [spinning, setSpinning] = useState(false);
  const drag = useRef<{
    id: number;
    x: number;
    y: number;
    from: Center;
    // Degrees per pixel at the globe's size when the press began.
    perPixel: number;
    moved: boolean;
    last: { x: number; y: number; t: number };
    speed: { lng: number; lat: number };
  } | null>(null);
  const fling = useRef(0);
  const dragged = useRef(false);

  useEffect(() => {
    setSpinning(!reducedMotion());
  }, []);

  // The slow turn: a frame at a time while the globe is on screen, none at
  // all while it is off.
  useEffect(() => {
    const el = stage.current;
    if (!spinning || !el) return;
    let frame = 0;
    let last = 0;
    const tick = (now: number) => {
      const elapsed = Math.min(now - last, 64);
      last = now;
      setCenter((c) => ({ ...c, lng: wrapLng(c.lng - elapsed * SPIN) }));
      frame = requestAnimationFrame(tick);
    };
    const seen = new IntersectionObserver(([entry]) => {
      cancelAnimationFrame(frame);
      frame = 0;
      if (entry?.isIntersecting ?? true) {
        last = performance.now();
        frame = requestAnimationFrame(tick);
      }
    });
    seen.observe(el);
    return () => {
      cancelAnimationFrame(frame);
      seen.disconnect();
    };
  }, [spinning]);

  useEffect(() => () => cancelAnimationFrame(fling.current), []);

  const stopMotion = () => {
    setSpinning(false);
    cancelAnimationFrame(fling.current);
  };

  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    stopMotion();
    dragged.current = false;
    const width = event.currentTarget.getBoundingClientRect().width;
    const now = performance.now();
    drag.current = {
      id: event.pointerId,
      x: event.clientX,
      y: event.clientY,
      from: center,
      perPixel: width > 0 ? SIZE / width / RADIUS / RAD : 0.2,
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
    const k = d.perPixel;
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
    if (reducedMotion()) return;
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
    const by = TURN[event.key];
    if (!by || event.target !== event.currentTarget) return;
    event.preventDefault();
    stopMotion();
    setCenter((c) => ({
      lng: wrapLng(c.lng + by[0]),
      lat: clampLat(c.lat + by[1])
    }));
  };

  return {
    stage,
    center,
    dragged,
    handlers: {
      onPointerDown,
      onPointerMove,
      onPointerUp,
      onPointerCancel: onPointerUp,
      onPointerEnter: () => setSpinning(false),
      onFocus: () => setSpinning(false),
      onKeyDown
    }
  };
};
