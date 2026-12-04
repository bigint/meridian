import { Icon, type IconName } from "@/components/icon";
import { Badge } from "@/components/page";
import { Tabs } from "@/components/ui/tabs";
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

// The tabs of a project's pages. Services is the project page; the
// Observability tab's page is its own route.
export const ProjectTabs = ({
  id,
  current,
  count
}: {
  id: number;
  current: "services" | "observability";
  count?: number;
}) => {
  return (
    <Tabs
      label="Project"
      tabs={[
        {
          href: `/projects/${id}`,
          label: "Services",
          current: current === "services",
          count
        },
        {
          href: `/projects/${id}/observability`,
          label: "Observability",
          current: current === "observability"
        }
      ]}
    />
  );
};

// A page's head: title (with a count or a picture), a line of facts, and
// the actions at the far end.
export const PageHead = ({
  title,
  lead,
  badge,
  meta,
  children
}: {
  title: string;
  lead?: React.ReactNode;
  badge?: React.ReactNode;
  meta?: React.ReactNode;
  children?: React.ReactNode;
}) => {
  return (
    <header className="flex flex-wrap items-start gap-x-4 gap-y-3">
      <div className="flex min-w-0 flex-col gap-1.5">
        <div className="flex flex-wrap items-center gap-2.5">
          {lead}
          <h1 className="text-lg font-bold tracking-tight">{title}</h1>
          {badge}
        </div>
        {meta && (
          <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-ink-muted">
            {meta}
          </div>
        )}
      </div>
      {children && (
        <div className="ms-auto flex flex-wrap items-center gap-2">
          {children}
        </div>
      )}
    </header>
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
