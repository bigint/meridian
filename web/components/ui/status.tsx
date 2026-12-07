import { Icon } from "@/components/icon";
import { cx } from "@/lib/cx";
import type { Look } from "@/lib/states";
import { badgeClass } from "./badge";
import type { Tone } from "./tone";

export const StatusBadge = ({ tone, icon, label }: Look) => {
  return (
    <span className={badgeClass(tone)}>
      <Icon name={icon} />
      {label}
    </span>
  );
};

const dotTone: Record<Tone, string> = {
  ok: "bg-ok",
  warn: "bg-warn",
  bad: "bg-bad",
  info: "bg-info",
  mute: "bg-mute",
  accent: "bg-accent"
};

export const dotClass = (tone: Tone): string => {
  return cx("inline-block size-2 shrink-0 rounded-full", dotTone[tone]);
};

export const StatusDot = ({ tone, label }: Pick<Look, "tone" | "label">) => {
  return (
    <span
      className={dotClass(tone)}
      role="img"
      aria-label={label}
      data-tooltip={label}
      // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the tooltip
      tabIndex={0}
    />
  );
};
