"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { PageTitle } from "@/components/page";
import { cx } from "@/lib/cx";

// The Settings sections, in the boards' order. Observability is a page of
// its own; the rest are cards on /settings.
const sections = [
  ["general", "General"],
  ["account", "Account"],
  ["sessions", "Sessions"],
  ["observability", "Observability"],
  ["about", "About"]
] as const;

const ownPage = new Set<string>(["observability"]);

const linkLook =
  "flex items-center rounded-lg px-2.5 py-1.75 text-ink-muted hover:bg-raised hover:text-ink aria-[current=location]:bg-accent-soft aria-[current=location]:font-medium aria-[current=location]:text-accent-strong aria-[current=page]:bg-accent-soft aria-[current=page]:font-medium aria-[current=page]:text-accent-strong";

// SettingsNav links the sections. On /settings a card is marked as the
// address's hash moves; on Observability its own page is.
function SettingsNav({ page }: { page: "settings" | "observability" }) {
  const [current, setCurrent] = useState<string>("general");
  useEffect(() => {
    if (page !== "settings") return;
    const follow = () => {
      const id = window.location.hash.slice(1);
      if (sections.some(([key]) => key === id)) setCurrent(id);
    };
    follow();
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, [page]);
  return (
    <nav
      aria-label="Settings sections"
      className="top-20 max-w-50 flex-[1_1_160px] lg:sticky"
    >
      <div className="flex flex-col gap-0.5">
        {sections.map(([id, label]) => {
          if (ownPage.has(id)) {
            const here = page === id;
            return (
              <Link
                key={id}
                href={`/settings/${id}`}
                aria-current={here ? "page" : undefined}
                className={linkLook}
              >
                {label}
              </Link>
            );
          }
          if (page === "settings") {
            return (
              <a
                key={id}
                href={`#${id}`}
                onClick={() => setCurrent(id)}
                aria-current={current === id ? "location" : undefined}
                className={linkLook}
              >
                {label}
              </a>
            );
          }
          return (
            <Link key={id} href={`/settings#${id}`} className={linkLook}>
              {label}
            </Link>
          );
        })}
      </div>
    </nav>
  );
}

// SettingsPage is a Settings page: its title and line, the section nav, and
// its cards in a column beside it.
export function SettingsPage({
  page,
  title,
  meta,
  children
}: {
  page: "settings" | "observability";
  title: string;
  meta: string;
  children: React.ReactNode;
}) {
  return (
    <>
      <header className="flex flex-col gap-1">
        <PageTitle>{title}</PageTitle>
        <p className="max-w-3xl text-xs text-ink-muted">{meta}</p>
      </header>
      <div className="flex flex-wrap items-start gap-8">
        <SettingsNav page={page} />
        <div className="flex min-w-0 flex-[999_1_560px] flex-col gap-4">
          {children}
        </div>
      </div>
    </>
  );
}

// SettingsCard is one card of a Settings page: a title (the anchor the nav
// links to), what sits at the far end of its title line, and its parts.
export function SettingsCard({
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
}) {
  return (
    <section
      id={id}
      aria-labelledby={`h-${id}`}
      className={cx(
        "min-w-0 scroll-mt-20 rounded-tile border bg-canvas",
        danger ? "border-bad-line" : "border-line"
      )}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
        <h2
          id={`h-${id}`}
          className="inline-flex items-center gap-2 text-sm font-medium"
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
}

// CardBody is a card's content, its parts spaced evenly.
export function CardBody({
  className,
  children
}: {
  // Layout only: gap, padding.
  className?: string;
  children: React.ReactNode;
}) {
  return (
    <div className={cx("flex flex-col gap-4 p-4", className)}>{children}</div>
  );
}

// CardFoot is a card's quiet last line: a button and a sentence, or just
// the sentence.
export function CardFoot({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-3 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
      {children}
    </div>
  );
}
