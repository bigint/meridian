import { motion, useReducedMotion } from "motion/react";
import { useLayoutEffect, useRef, useState } from "react";
import { cx } from "@/lib/cx";
import { enter } from "@/lib/motion";

type Box = { x: number; y: number; width: number; height: number };

const CHOSEN =
  ':scope > [aria-pressed="true"], :scope > [aria-current="true"], :scope > [aria-current="page"]';

// Put it first in a relative row; the row's data-glide makes the items drop their own fill.
export const Glide = ({ className }: { className: string }) => {
  const self = useRef<HTMLSpanElement>(null);
  const [box, setBox] = useState<Box | null>(null);
  const reduced = useReducedMotion() ?? false;

  useLayoutEffect(() => {
    const row = self.current?.parentElement;
    if (!row) return;
    const measure = () => {
      const on = row.querySelector<HTMLElement>(CHOSEN);
      if (!on) {
        row.removeAttribute("data-glide");
        setBox(null);
        return;
      }
      row.setAttribute("data-glide", "");
      setBox({
        x: on.offsetLeft,
        y: on.offsetTop,
        width: on.offsetWidth,
        height: on.offsetHeight
      });
    };
    measure();
    const changes = new MutationObserver(measure);
    changes.observe(row, {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: ["aria-pressed", "aria-current"]
    });
    const sizes = new ResizeObserver(measure);
    sizes.observe(row);
    return () => {
      changes.disconnect();
      sizes.disconnect();
      row.removeAttribute("data-glide");
    };
  }, []);

  return (
    <span ref={self} aria-hidden="true" className="contents">
      {box && (
        <motion.span
          className={cx("pointer-events-none absolute top-0 left-0", className)}
          initial={false}
          animate={box}
          transition={reduced ? { duration: 0 } : { ...enter, duration: 0.22 }}
        />
      )}
    </span>
  );
};
