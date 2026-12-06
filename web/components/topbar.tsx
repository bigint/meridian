import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { Link } from "@/components/link";
import { Button } from "@/components/ui/button";
import { api, done } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import { startOver } from "@/lib/api/query-client";
import { usePathname } from "@/lib/navigation";
import { useMac } from "@/lib/use-mac";
import { usePopover } from "@/lib/use-popover";
import { Avatar } from "./avatar";
import { CrumbSwitch } from "./crumb-switch";
import { type Crumb, useCurrentCrumbs } from "./crumbs";
import { Icon } from "./icon";
import { placeFor } from "./places";
import { Search } from "./search";
import { ThemeSwitch } from "./theme-switch";

// signOut ends the session and starts over at the sign-in page. It goes
// there even when the API can't be reached.
const signOut = async () => {
  try {
    await done(api.DELETE("/api/session"));
  } catch {
    // The session itself stays valid on the API's side until it idles out.
  }
  startOver("/sign-in");
};

// One crumb: a link to its page, or the page itself when it is the last,
// then, for a project or a service, the button that switches to another.
const CrumbItem = ({ crumb, last }: { crumb: Crumb; last: boolean }) => {
  const anchor = useRef<HTMLSpanElement>(null);
  return (
    <li
      className={
        last ? "flex min-w-0 items-center" : "flex items-center gap-1.5"
      }
    >
      <span
        ref={anchor}
        className={
          last
            ? "flex min-w-0 items-center gap-0.5"
            : "flex items-center gap-0.5"
        }
      >
        {crumb.href && !last ? (
          <Link href={crumb.href} className="whitespace-nowrap hover:text-ink">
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
        {crumb.switch && <CrumbSwitch of={crumb.switch} anchor={anchor} />}
      </span>
      {!last && (
        <span aria-hidden="true" className="text-ink-subtle">
          /
        </span>
      )}
    </li>
  );
};

// Where the page is: the crumbs it set, else the place the path belongs to.
// The last one is the page itself.
const Crumbs = () => {
  const pathname = usePathname();
  const set = useCurrentCrumbs();
  const place = placeFor(pathname);
  const seen = new Map<string, number>();
  const crumbs = (set ?? (place ? [{ label: place.label }] : [])).map(
    (crumb: Crumb) => {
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
        {crumbs.map((crumb, i) => (
          <CrumbItem
            key={crumb.key}
            crumb={crumb}
            last={i === crumbs.length - 1}
          />
        ))}
      </ol>
    </nav>
  );
};

// ⌘K (Ctrl+K elsewhere) jumps to the search box. Some keydowns (autofill,
// an input method) carry no key at all.
const useSearchShortcut = () => {
  useEffect(() => {
    const down = (event: KeyboardEvent) => {
      if (event.key?.toLowerCase() !== "k" || !(event.metaKey || event.ctrlKey))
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
};

// The search shortcut's hint: ⌘K on a Mac, Ctrl K elsewhere.
const ShortcutHint = () => {
  const apple = useMac();
  return (
    <span
      className="pointer-events-none absolute end-2 top-1/2 -translate-y-1/2 rounded border border-line bg-surface px-1.5 font-mono text-2xs text-ink-faint max-md:hidden group-has-[:focus]/search:hidden group-has-[:not(:placeholder-shown)]/search:hidden"
      aria-hidden="true"
    >
      {apple ? "⌘K" : "Ctrl K"}
    </span>
  );
};

// The person on the right, and on phones the button that opens the
// navigation drawer, with search on the left. The search keeps its own width
// and gives way first when the breadcrumbs need room, so a page's crumbs
// arriving never move it. The account button stays lit
// while its menu is open; the menu drops in and out (lib/use-popover.ts), and
// its narrow-screen cap is the shell exception in app.css. It is the page's
// banner landmark.
export const Topbar = () => {
  const { data: session } = useQuery(queries.session());
  useSearchShortcut();
  const opener = useRef<HTMLButtonElement>(null);
  const menu = usePopover<HTMLDivElement>("menu", opener);
  return (
    <header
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

      <div className="group/search relative ms-auto flex min-w-0 shrink-100 justify-end">
        <Search />
        <ShortcutHint />
      </div>

      <div>
        {session ? (
          <button
            ref={opener}
            type="button"
            aria-expanded={menu.open}
            aria-controls="account-menu"
            onClick={menu.toggle}
            className="flex cursor-pointer items-center gap-2 rounded-md border-0 bg-transparent py-1 ps-1 pe-2 text-ink-muted hover:bg-raised hover:text-ink aria-expanded:bg-raised aria-expanded:text-ink"
            aria-label={`Account: ${session.user.display_name}`}
          >
            <Avatar
              name={session.user.display_name}
              email={session.user.email_address}
              small
            />
            <span className="text-sm max-sm:hidden">
              {session.user.display_name}
            </span>
            <Icon name="chevron" className="size-3.5 text-ink-subtle" />
          </button>
        ) : (
          <span
            className="block size-7 rounded-full bg-raised"
            aria-hidden="true"
          />
        )}
        <div
          ref={menu.ref}
          id="account-menu"
          popover="manual"
          className="fixed end-4 top-13 w-68 origin-top-right overflow-hidden rounded-lg border border-line bg-canvas shadow-lg lg:end-8"
        >
          {session && (
            <div className="flex items-center gap-2 border-line p-3 not-first:border-t">
              <Avatar
                name={session.user.display_name}
                email={session.user.email_address}
              />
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
          {/* The switch names its own group "Theme"; the heading is for the eye. */}
          <div className="border-line p-3 not-first:border-t">
            <p
              className="mb-2 text-xs font-medium text-ink-muted"
              aria-hidden="true"
            >
              Theme
            </p>
            <ThemeSwitch />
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
    </header>
  );
};
