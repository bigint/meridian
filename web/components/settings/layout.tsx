"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { Icon, type IconName } from "@/components/icon";
import { cx } from "@/lib/cx";

// A section of a settings area: its path under the area's base, its name
// and its icon.
export type SettingsSection = [string, string, IconName];

// The Settings sections, in order, each a page of its own under /settings.
// /settings opens the first.
// The icons are the ones the sidebar and the cards use for the same things.
const sections: SettingsSection[] = [
  ["account", "Account", "user"],
  ["hub", "Meridian's location", "pin"],
  ["github", "GitHub", "git_host"],
  ["cloudflare", "Cloudflare", "traffic"],
  ["database", "Database", "database"],
  ["about", "About", "info"]
];

// The main sidebar's link look: size, gap, colours and the current one.
const linkLook =
  "flex items-center gap-3 rounded-lg px-2.5 py-2 text-sm text-ink-muted icons:size-4.5 hover:bg-raised hover:text-ink aria-[current=page]:bg-accent-soft aria-[current=page]:font-medium aria-[current=page]:text-accent";

// SettingsNav links the sections down the left, the one on screen marked
// as the page. On a narrow screen it sits above the content.
const SettingsNav = ({
  base,
  sections,
  label,
  note
}: {
  base: string;
  sections: SettingsSection[];
  label: string;
  note?: React.ReactNode;
}) => {
  const pathname = usePathname();
  return (
    <nav
      aria-label={label}
      className="top-17 max-w-50 flex-[1_1_160px] lg:sticky"
    >
      <div className="flex flex-col gap-1">
        {sections.map(([id, label, icon]) => {
          const href = `${base}/${id}`;
          const here = pathname === href || pathname.startsWith(`${href}/`);
          return (
            <Link
              key={id}
              href={href}
              aria-current={here ? "page" : undefined}
              className={linkLook}
            >
              <Icon name={icon} />
              {label}
            </Link>
          );
        })}
      </div>
      {note && <p className="px-2.5 pt-3 text-xs text-ink-muted">{note}</p>}
    </nav>
  );
};

// SettingsFrame is what every settings page shares: the section nav on the
// left, and the page's content beside it. The breadcrumbs name the page, so
// there is no visible title. Without sections it is Meridian's own Settings;
// a server's, a project's or a service's settings pass theirs, and a note
// under the nav if they have one.
export const SettingsFrame = ({
  base = "/settings",
  sections: own = sections,
  label = "Settings sections",
  note,
  children
}: {
  base?: string;
  sections?: SettingsSection[];
  label?: string;
  note?: React.ReactNode;
  children: React.ReactNode;
}) => {
  return (
    <div className="flex flex-wrap items-start gap-8">
      <SettingsNav base={base} sections={own} label={label} note={note} />
      <div className="flex min-w-0 flex-[999_1_560px] flex-col gap-4">
        {children}
      </div>
    </div>
  );
};

// SettingsTab is one section's content: its name as the page's heading,
// for screen readers only (the breadcrumbs show it), then its cards.
export const SettingsTab = ({
  title,
  children
}: {
  title: string;
  children: React.ReactNode;
}) => {
  return (
    <>
      <h1 className="sr-only">{title}</h1>
      {children}
    </>
  );
};

// SettingsCard is one card of a Settings page: a title, what sits at the far
// end of its title line, and its parts. The id only labels the section.
export const SettingsCard = ({
  id,
  title,
  end,
  danger = false,
  children
}: {
  id: string;
  title: React.ReactNode;
  end?: React.ReactNode;
  danger?: boolean;
  children: React.ReactNode;
}) => {
  return (
    <section
      id={id}
      aria-labelledby={`h-${id}`}
      className={cx(
        "min-w-0 rounded-card border bg-canvas",
        danger ? "border-bad-line" : "border-line"
      )}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
        <h2
          id={`h-${id}`}
          className="inline-flex items-center gap-2 text-sm font-semibold"
        >
          {title}
        </h2>
        {typeof end === "string" ? (
          <span className="text-xs text-ink-muted">{end}</span>
        ) : (
          end
        )}
      </div>
      {children}
    </section>
  );
};

// CardBody is a card's content, its parts spaced evenly.
export const CardBody = ({
  className,
  children
}: {
  // Layout only: gap, padding.
  className?: string;
  children: React.ReactNode;
}) => {
  return (
    <div className={cx("flex flex-col gap-4 p-4", className)}>{children}</div>
  );
};

// CardFoot is a card's quiet last line: a sentence, and the card's action
// at the far end. A settings form's action is one primary small "Save" (the
// card's title already names what it saves).
export const CardFoot = ({
  action,
  children
}: {
  action?: React.ReactNode;
  children?: React.ReactNode;
}) => {
  return (
    <div className="flex flex-wrap items-center gap-3 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
      {children}
      {action && (
        <div className="ms-auto flex items-center gap-2">{action}</div>
      )}
    </div>
  );
};
