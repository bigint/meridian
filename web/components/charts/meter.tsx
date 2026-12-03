"use client";

import { cx } from "@/lib/cx";
import { type ChartTone, toneBg } from "./format";
import { percent, useVars } from "./vars";

// level is how full a share reads: bad from 90%, warn from 75%.
const level = (share: number | null): "warn" | "bad" | null => {
  if (share == null) return null;
  return share >= 0.9 ? "bad" : share >= 0.75 ? "warn" : null;
};

// A thin bar filled to value of max, beside the figure it draws: screen
// readers read the figure, so the bar is hidden from them. tone="level"
// fills it in the first chart hue, turning warn from 75% and bad from 90%.
// Its width comes from className (min-w-12 by default, and as wide as its
// box).
export const Meter = ({
  value,
  max,
  tone = "1",
  className
}: {
  value: number | null;
  max: number;
  tone?: ChartTone | "level";
  // Size and layout only.
  className?: string;
}) => {
  const share = value != null && max > 0 ? value / max : null;
  const fill = useVars<HTMLSpanElement>({ "--share": percent(share ?? 0) });
  const shown = tone === "level" ? (level(share) ?? "1") : tone;
  return (
    <span
      className={cx(
        "block h-1.5 overflow-hidden rounded-full bg-raised",
        className ?? "min-w-12"
      )}
      aria-hidden="true"
    >
      <span
        ref={fill}
        className={cx(
          "block h-full w-(--share,0%) rounded-full motion-safe:transition-all motion-safe:duration-400 motion-safe:ease-out",
          toneBg[shown]
        )}
      ></span>
    </span>
  );
};
