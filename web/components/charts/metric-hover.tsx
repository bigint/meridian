import { useEffect, useLayoutEffect, useRef } from "react";
import { type Plot, W } from "./draw";
import { useHoverSync } from "./hover-sync";

const STEP: Record<string, (i: number, last: number) => number> = {
  ArrowLeft: (i) => Math.max(i - 1, 0),
  ArrowRight: (i, last) => (i < 0 ? last : Math.min(i + 1, last)),
  Home: () => 0,
  End: (_, last) => last
};

// Sets the shared hovered time from the pointer or the arrow keys.
export const HoverLayer = ({ plot, title }: { plot: Plot; title: string }) => {
  const sync = useHoverSync();
  const layer = useRef<HTMLDivElement>(null);
  // The listeners read the latest plot and time through a ref, so they are added once.
  const latest = useRef({ plot, sync });
  useLayoutEffect(() => {
    latest.current = { plot, sync };
  }, [plot, sync]);

  useEffect(() => {
    const el = layer.current;
    if (!el) return;
    const move = (event: PointerEvent) => {
      const { plot, sync } = latest.current;
      const box = el.getBoundingClientRect();
      if (box.width === 0) return;
      const at = ((event.clientX - box.left) / box.width) * W;
      let best: number | null = null;
      for (const t of plot.times) {
        if (
          best == null ||
          Math.abs(plot.x(t) - at) < Math.abs(plot.x(best) - at)
        ) {
          best = t;
        }
      }
      sync.set(best);
    };
    const leave = () => latest.current.sync.set(null);
    const key = (event: KeyboardEvent) => {
      const { plot, sync } = latest.current;
      if (event.key === "Escape") return sync.set(null);
      const step = STEP[event.key];
      const { times } = plot;
      if (!step || times.length === 0) return;
      event.preventDefault();
      const i = sync.t == null ? -1 : times.indexOf(sync.t);
      sync.set(times[step(i, times.length - 1)] ?? null);
    };
    el.addEventListener("pointermove", move);
    el.addEventListener("pointerleave", leave);
    el.addEventListener("keydown", key);
    el.addEventListener("blur", leave);
    return () => {
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerleave", leave);
      el.removeEventListener("keydown", key);
      el.removeEventListener("blur", leave);
    };
  }, []);

  return (
    <div
      ref={layer}
      // biome-ignore lint/a11y/noNoninteractiveTabindex: the arrow keys step through the plot's times
      tabIndex={0}
      role="application"
      aria-label={`${title}: use the arrow keys to read values`}
      className="absolute inset-0 cursor-crosshair touch-pan-y"
    />
  );
};
