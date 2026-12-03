import Link from "next/link";
import { Icon } from "@/components/icon";
import { ButtonLink } from "@/components/ui/button";
import { cx } from "@/lib/cx";

// A small rounded toggle: a level, a container, Wrap, Follow. Pressed, it
// takes the accent.
export const chipClass = cx(
  "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border border-line bg-canvas px-2.5 text-control whitespace-nowrap text-ink-muted icons:size-3.5",
  "hover:text-ink aria-pressed:border-accent/40 aria-pressed:bg-accent-soft aria-pressed:text-accent-strong"
);

// A chip that only says something: not a button.
export const tagClass =
  "inline-flex h-7 items-center gap-1.5 rounded-full border border-line bg-canvas px-2.5 text-control whitespace-nowrap text-ink-muted icons:size-3.5";

// The explorer's address for a query: the project's Observability page with
// the query and range in the URL. Only the query text goes in it.
export const explorerHref = (
  projectId: number,
  query: string,
  range: string
): string => {
  const params = new URLSearchParams({ q: query, range });
  return `/projects/${projectId}/observability?${params.toString()}`;
};

// MQL's quoted value: only " and \ are escaped.
export const quoted = (value: string): string => {
  return `"${value.replace(/[\\"]/g, (c) => `\\${c}`)}"`;
};

// The line a logs view shows while no ClickHouse is connected: it keeps
// only live lines.
export const LiveOnlyNote = () => {
  return (
    <p className="flex items-center gap-2 text-xs text-ink-muted">
      <Icon name="info" className="shrink-0 text-info" />
      <span>
        Only live lines. Connect ClickHouse in{" "}
        <Link href="/settings/observability">Settings → Observability</Link> to
        keep history.
      </span>
    </p>
  );
};

// The explorer link, as the logs views show it.
export const ExplorerLink = ({ href }: { href: string }) => {
  return (
    <ButtonLink href={href} size="small">
      <Icon name="search" />
      Open in explorer
    </ButtonLink>
  );
};
