import { Link } from "@/components/link";
import { cx } from "@/lib/cx";
import { dotClass } from "./status";
import type { Tone } from "./tone";

// chipClass is a chip's look: a small rounded pill for a filter, a tag or a
// toggle. A chip you can press lights up on hover, and takes the accent
// while it is on (aria-pressed, or aria-current for a link).
export const chipClass = (interactive = false): string => {
  return cx(
    "inline-flex h-7 max-w-full items-center gap-1.5 rounded-full border border-line bg-canvas px-2.5 text-control whitespace-nowrap text-ink-muted icons:size-3.5",
    interactive &&
      "cursor-pointer hover:bg-surface hover:text-ink aria-pressed:border-accent/40 aria-pressed:bg-accent-soft aria-pressed:text-accent-strong aria-[current=true]:border-accent/40 aria-[current=true]:bg-accent-soft aria-[current=true]:text-accent-strong"
  );
};

// Chip is one pill: a tag that only says something, a filter link (href,
// current when it is the filter on), or a toggle button (pressed and
// onClick). tone puts a state's dot before the text; count a figure after.
export const Chip = ({
  tone,
  count,
  href,
  current,
  pressed,
  onClick,
  children
}: {
  tone?: Tone;
  count?: number;
  href?: string;
  current?: boolean;
  pressed?: boolean;
  onClick?: () => void;
  children: React.ReactNode;
}) => {
  const body = (
    <>
      {tone && <span className={dotClass(tone)} aria-hidden="true" />}
      <span className="truncate">{children}</span>
      {count !== undefined && <b className="font-semibold text-ink">{count}</b>}
    </>
  );
  if (href !== undefined) {
    return (
      <Link
        href={href}
        className={chipClass(true)}
        aria-current={current ? "true" : undefined}
      >
        {body}
      </Link>
    );
  }
  if (onClick) {
    return (
      <button
        type="button"
        className={chipClass(true)}
        aria-pressed={pressed}
        onClick={onClick}
      >
        {body}
      </button>
    );
  }
  return <span className={chipClass()}>{body}</span>;
};
