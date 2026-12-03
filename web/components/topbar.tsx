"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect } from "react";
import { Button } from "@/components/ui/button";
import { api, done } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import { startOver } from "@/lib/api/query-client";
import { Avatar } from "./avatar";
import { useCurrentCrumbs } from "./crumbs";
import { Icon } from "./icon";
import { placeFor } from "./places";
import { Search } from "./search";
import { type Theme, ThemeSwitch } from "./theme-switch";

// signOut ends the session and starts over at the sign-in page. It goes
// there even when the API can't be reached.
async function signOut() {
  try {
    await done(api.DELETE("/api/session"));
  } catch {
    // The session itself stays valid on the API's side until it idles out.
  }
  startOver("/sign-in");
}

// Where the page is: the crumbs it set, else the place the path belongs to.
// The last one is the page itself.
function Crumbs() {
  const pathname = usePathname();
  const set = useCurrentCrumbs();
  const place = placeFor(pathname);
  const seen = new Map<string, number>();
  const crumbs = (set ?? (place ? [{ label: place.label }] : [])).map(
    (crumb: { label: string; href?: string }) => {
      const id = `${crumb.href ?? ""}|${crumb.label}`;
      const n = seen.get(id) ?? 0;
      seen.set(id, n + 1);
      return { ...crumb, key: `${id}|${n}` };
    }
  );
  if (crumbs.length === 0) return null;
  return (
    <nav aria-label="Breadcrumb" className="min-w-0 max-md:hidden">
      <ol className="flex items-center gap-1.5 text-sm text-ink-muted">
        {crumbs.map((crumb, i) => {
          const last = i === crumbs.length - 1;
          return (
            <li
              key={crumb.key}
              className={
                last ? "flex min-w-0 items-center" : "flex items-center gap-1.5"
              }
            >
              {crumb.href && !last ? (
                <Link
                  href={crumb.href}
                  className="whitespace-nowrap hover:text-ink"
                >
                  {crumb.label}
                </Link>
              ) : (
                <span
                  className={last ? "truncate font-medium text-ink" : undefined}
                  aria-current={last ? "page" : undefined}
                >
                  {crumb.label}
                </span>
              )}
              {!last && (
                <span aria-hidden="true" className="text-ink-faint">
                  /
                </span>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

// ⌘K (Ctrl+K elsewhere) jumps to the search box.
function useSearchShortcut() {
  useEffect(() => {
    const down = (event: KeyboardEvent) => {
      if (event.key.toLowerCase() !== "k" || !(event.metaKey || event.ctrlKey))
        return;
      const box = document.getElementById("jump-q");
      if (!box || document.querySelector("dialog[open]")) return;
      const target = event.target;
      if (
        target instanceof HTMLElement &&
        target !== box &&
        target.closest("input, textarea, select, [contenteditable]")
      )
        return;
      event.preventDefault();
      box.focus();
    };
    document.addEventListener("keydown", down);
    return () => document.removeEventListener("keydown", down);
  }, []);
}

// The person on the right, and on phones the button that opens the
// navigation drawer, with search on the left. The account button stays lit
// while its menu is open; the menu's narrow-screen cap is the shell exception
// in app.css.
export function Topbar({ theme }: { theme: Theme }) {
  const { data: session } = useQuery(queries.session());
  useSearchShortcut();
  return (
    <div
      id="topbar"
      className="sticky top-0 z-30 flex h-12 items-center gap-3 border-b border-line bg-canvas/95 px-4 backdrop-blur-sm lg:px-8"
    >
      <Button
        type="button"
        popoverTarget="sidebar"
        variant="plain"
        size="icon"
        className="lg:hidden"
        aria-label="Menu"
        data-tooltip="Menu"
      >
        <Icon name="menu" />
      </Button>

      <Crumbs />

      <div className="group/search relative ms-auto flex min-w-0 flex-1 justify-end">
        <Search />
        <span
          className="pointer-events-none absolute end-2 top-1/2 -translate-y-1/2 rounded border border-line bg-surface px-1.5 font-mono text-[0.6875rem] text-ink-faint max-md:hidden group-has-[:focus]/search:hidden group-has-[:not(:placeholder-shown)]/search:hidden"
          aria-hidden="true"
        >
          ⌘K
        </span>
      </div>

      <div className="group/account">
        {session ? (
          <button
            type="button"
            popoverTarget="account"
            className="flex cursor-pointer items-center gap-2 rounded-md border-0 bg-transparent py-1 ps-1 pe-2 text-ink-muted group-has-open/account:bg-raised group-has-open/account:text-ink hover:bg-raised hover:text-ink"
            aria-label={`Account: ${session.user.display_name}`}
          >
            <Avatar name={session.user.display_name} small />
            <span className="text-sm max-sm:hidden">
              {session.user.display_name}
            </span>
            <Icon name="chevron" className="size-3.5 text-ink-faint" />
          </button>
        ) : (
          <span
            className="block size-7 rounded-full bg-raised"
            aria-hidden="true"
          />
        )}
        <div
          id="account"
          popover="auto"
          className="fixed end-4 top-13 w-68 overflow-hidden rounded-lg border border-line bg-canvas shadow-lg lg:end-6"
        >
          {session && (
            <div className="flex items-center gap-2 border-line p-3 not-first:border-t">
              <Avatar name={session.user.display_name} />
              <div className="min-w-0">
                <p className="truncate font-semibold">
                  {session.user.display_name}
                </p>
                <p className="truncate text-xs text-ink-muted">
                  {session.user.email_address}
                </p>
              </div>
            </div>
          )}
          {/* biome-ignore lint/a11y/useSemanticElements: a menu section of buttons, not a form, so not a fieldset */}
          <div
            className="border-line p-3 not-first:border-t"
            role="group"
            aria-labelledby="theme-label"
          >
            <p
              id="theme-label"
              className="mb-2 text-xs font-semibold tracking-wider text-ink-muted uppercase"
            >
              Theme
            </p>
            <ThemeSwitch theme={theme} />
          </div>
          <div className="border-line p-1 not-first:border-t">
            <button
              type="button"
              onClick={signOut}
              className="flex w-full cursor-pointer items-center gap-2 rounded-md border-0 bg-transparent px-2 py-1.5 text-start text-sm text-ink hover:bg-raised icons:size-4 icons:text-ink-muted"
            >
              <Icon name="sign_out" />
              Sign out
            </button>
          </div>
          {session && (
            <p className="border-line p-3 text-xs text-ink-muted not-first:border-t">
              Meridian {session.version}
            </p>
          )}
        </div>
      </div>
    </div>
  );
}
