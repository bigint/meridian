import { Icon } from "@/components/icon";
import { cx } from "@/lib/cx";
import type { Look } from "@/lib/states";
import { badgeClass } from "./badge";
import type { Tone } from "./tone";

// StatusBadge is a state as a tinted badge with its icon and word: a
// deployment's status, a drift state. Give it a look from lib/states.ts:
// <StatusBadge {...deploymentLook(status)} />.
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

// dotClass is a state's dot as decoration, beside a word that says it.
export const dotClass = (tone: Tone): string => {
  return cx("inline-block size-2 shrink-0 rounded-full", dotTone[tone]);
};

// StatusDot is a state where only a dot fits: a table cell, a row's lead.
// It is never colour alone: screen readers hear the word, and the pointer
// and the keyboard (it takes focus) get it as a tooltip.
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
