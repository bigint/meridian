import { Icon, type IconName } from "@/components/icon";
import { Badge } from "@/components/page";
import type { Tone } from "@/components/ui/tone";
import { cx } from "@/lib/cx";
import type { Health } from "./data";

const dotTone: Record<Tone, string> = {
  ok: "bg-ok",
  warn: "bg-warn",
  bad: "bg-bad",
  info: "bg-info",
  mute: "bg-mute",
  accent: "bg-accent"
};

// A small round state marker; the word beside it carries the meaning.
export const Dot = ({ tone }: { tone: Tone }) => {
  return (
    <span
      aria-hidden="true"
      className={cx("inline-block size-2 shrink-0 rounded-full", dotTone[tone])}
    />
  );
};

// The square tile a project, service or source wears for a picture.
export const Tile = ({
  icon,
  size = "md",
  label
}: {
  icon: IconName;
  size?: "md" | "lg";
  label?: string;
}) => {
  return (
    <span
      className={cx(
        "grid shrink-0 place-items-center rounded-lg bg-raised text-ink-muted",
        size === "lg" ? "size-10" : "size-9"
      )}
      {...(label ? { role: "img", "aria-label": label } : {})}
    >
      <Icon name={icon} size={size === "lg" ? 20 : 18} />
    </span>
  );
};

export const HealthBadge = ({ health }: { health: Health }) => {
  return (
    <Badge tone={health.tone}>
      <Icon
        name={health.icon}
        className={health.icon === "spinner" ? "motion-safe:animate-spin" : ""}
      />
      {health.label}
    </Badge>
  );
};

// A service's state as a dot and a word.
export const StateWord = ({ tone, word }: { tone: Tone; word: string }) => {
  return (
    <span className="inline-flex items-center gap-1.5">
      <Dot tone={tone} />
      {word}
    </span>
  );
};
