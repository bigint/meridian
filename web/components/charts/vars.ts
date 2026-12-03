"use client";

import { useLayoutEffect, useRef } from "react";

// useVars sets CSS custom properties on an element through the DOM, for the
// positions and widths utilities read with w-(--share) or left-(--at): the
// CSP allows no style attribute, and a style prop would render one on the
// server. The layout effect sets them before the browser paints.
export const useVars = <T extends HTMLElement | SVGElement>(
  vars: Record<`--${string}`, string>
) => {
  const ref = useRef<T>(null);
  const key = Object.entries(vars)
    .map(([name, value]) => `${name}\n${value}`)
    .join("\n\n");
  useLayoutEffect(() => {
    const style = ref.current?.style;
    if (!style) return;
    for (const pair of key.split("\n\n")) {
      const [name, value] = pair.split("\n");
      if (name && value !== undefined) style.setProperty(name, value);
    }
  }, [key]);
  return ref;
};

// percent is a fraction as a CSS percentage, clamped to 0–100%.
export const percent = (fraction: number): string => {
  const f = Number.isFinite(fraction) ? Math.min(Math.max(fraction, 0), 1) : 0;
  return `${(f * 100).toFixed(2)}%`;
};
