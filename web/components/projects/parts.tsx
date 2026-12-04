import { Icon, type IconName } from "@/components/icon";
import { Badge } from "@/components/page";
import { StatusDot } from "@/components/ui/status";
import type { Tone } from "@/components/ui/tone";
import { cx } from "@/lib/cx";
import type { Look } from "@/lib/states";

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

// A project's health as a badge: an icon and a word as well as a tint.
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

// A service's name with its state's dot; the dot says the state's word to
// screen readers and as its tooltip.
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

// A commit or image version cut to 7, with the whole of it as a tooltip
// the keyboard reaches too.
export const ShortSha = ({ sha }: { sha: string }) => {
  return (
    // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the full version
    <code data-tooltip={sha} tabIndex={0}>
      {sha.slice(0, 7)}
    </code>
  );
};
