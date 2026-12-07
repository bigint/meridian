import { Icon, type IconName } from "@/components/icon";
import { Badge } from "@/components/page";
import { StatusDot } from "@/components/ui/status";
import type { Tone } from "@/components/ui/tone";
import { cx } from "@/lib/cx";
import type { Look } from "@/lib/states";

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

export const HealthBadge = ({ health }: { health: Look }) => {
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

export const StateWord = ({
  tone,
  word,
  name
}: {
  tone: Tone;
  word: string;
  name: string;
}) => {
  return (
    <span className="inline-flex items-center gap-1.5">
      <StatusDot tone={tone} label={word} />
      {name}
    </span>
  );
};
