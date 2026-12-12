import { useCallback, useEffect, useRef, useState } from "react";
import type { Rect } from "./canvas-layout";

// The canvas's pan, in screen pixels, and its zoom.
export type View = { x: number; y: number; k: number };

export const MIN_ZOOM = 0.25;
export const MAX_ZOOM = 2;
// Room left around the cards when the view fits them.
const PAD = 48;
// A wheel's line, in pixels, for browsers that scroll by lines.
const LINE = 16;

const clamp = (k: number): number => Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, k));

/**
 * Pans with a drag on the empty canvas or a scroll, and zooms with a pinch or
 * Ctrl (⌘ on a Mac) and the wheel, around the pointer. Cards and the floating
 * controls take their own pointer: mark them `data-canvas-item`.
 */
export const useViewport = () => {
  const ref = useRef<HTMLDivElement>(null);
  const [view, setView] = useState<View>({ x: 0, y: 0, k: 1 });
  const [panning, setPanning] = useState(false);

  // Zoom keeping the screen point (px, py) under the same spot of the canvas.
  const zoomAt = useCallback(
    (to: (k: number) => number, px: number, py: number) => {
      setView((v) => {
        const k = clamp(to(v.k));
        const f = k / v.k;
        return { k, x: px - (px - v.x) * f, y: py - (py - v.y) * f };
      });
    },
    []
  );

  const zoomTo = useCallback(
    (to: (k: number) => number) => {
      const el = ref.current;
      if (!el) return;
      zoomAt(to, el.clientWidth / 2, el.clientHeight / 2);
    },
    [zoomAt]
  );

  // The whole of box in view, no closer than most.
  const fit = useCallback((box: Rect, most = 1) => {
    const el = ref.current;
    if (!el || box.w <= 0 || box.h <= 0) return;
    const k = clamp(
      Math.min(
        (el.clientWidth - PAD * 2) / box.w,
        (el.clientHeight - PAD * 2) / box.h,
        most
      )
    );
    setView({
      k,
      x: (el.clientWidth - box.w * k) / 2 - box.x * k,
      y: (el.clientHeight - box.h * k) / 2 - box.y * k
    });
  }, []);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const wheel = (event: WheelEvent) => {
      event.preventDefault();
      const scale = event.deltaMode === 1 ? LINE : 1;
      const dx = event.deltaX * scale;
      const dy = event.deltaY * scale;
      if (event.ctrlKey || event.metaKey) {
        const at = el.getBoundingClientRect();
        // A pinch sends small steps, a wheel big ones: both zoom about 10% a notch at most.
        const step = Math.max(-10, Math.min(10, dy));
        zoomAt(
          (k) => k * Math.exp(-step * 0.01),
          event.clientX - at.left,
          event.clientY - at.top
        );
        return;
      }
      setView((v) => ({ ...v, x: v.x - dx, y: v.y - dy }));
    };
    const down = (event: PointerEvent) => {
      if (event.button !== 0 && event.button !== 1) return;
      if (
        event.target instanceof Element &&
        event.target.closest("[data-canvas-item]")
      )
        return;
      event.preventDefault();
      let last = { x: event.clientX, y: event.clientY };
      setPanning(true);
      const move = (m: PointerEvent) => {
        const dx = m.clientX - last.x;
        const dy = m.clientY - last.y;
        last = { x: m.clientX, y: m.clientY };
        setView((v) => ({ ...v, x: v.x + dx, y: v.y + dy }));
      };
      const up = () => {
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
        window.removeEventListener("pointercancel", up);
        setPanning(false);
      };
      window.addEventListener("pointermove", move);
      window.addEventListener("pointerup", up);
      window.addEventListener("pointercancel", up);
    };
    // Focus moving to a card off screen scrolls even a box that hides its
    // overflow, which would shift the canvas under the pan: undo it.
    const scrolled = () => {
      el.scrollTop = 0;
      el.scrollLeft = 0;
    };
    el.addEventListener("wheel", wheel, { passive: false });
    el.addEventListener("pointerdown", down);
    el.addEventListener("scroll", scrolled);
    return () => {
      el.removeEventListener("wheel", wheel);
      el.removeEventListener("pointerdown", down);
      el.removeEventListener("scroll", scrolled);
    };
  }, [zoomAt]);

  return { ref, view, panning, zoomTo, fit };
};
