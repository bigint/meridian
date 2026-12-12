import { useQuery } from "@tanstack/react-query";
import { useRef } from "react";
import { del } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import { startOver } from "@/lib/api/query-client";
import { usePopover } from "@/lib/use-popover";
import { Avatar } from "./avatar";
import { Icon } from "./icon";
import { ThemeSwitch } from "./theme-switch";

const GUTTER = 8;
const GAP = 6;

// Goes to sign-in even when the API can't be reached.
const signOut = async () => {
  try {
    await del("/api/session");
  } catch {
    // The session stays valid on the API's side until it idles out.
  }
  startOver("/sign-in");
};

// Who's signed in, at the sidebar's foot: the theme and sign out open above it.
export const AccountMenu = () => {
  const { data: session } = useQuery(queries.session());
  const opener = useRef<HTMLButtonElement>(null);
  const menu = usePopover<HTMLDivElement>("menu", opener);

  // Above the button, its left edge on the button's, kept on screen.
  const place = () => {
    const el = menu.ref.current;
    const at = opener.current?.getBoundingClientRect();
    if (!el || !at) return;
    const width = el.offsetWidth || 272;
    const left = Math.min(
      Math.max(at.left, GUTTER),
      window.innerWidth - GUTTER - width
    );
    el.style.setProperty("left", `${Math.round(left)}px`);
    el.style.setProperty(
      "bottom",
      `${Math.round(window.innerHeight - at.top + GAP)}px`
    );
  };

  if (!session) {
    return (
      <span className="block h-11 rounded-lg bg-raised" aria-hidden="true" />
    );
  }
  return (
    <div>
      <button
        ref={opener}
        type="button"
        aria-expanded={menu.open}
        aria-controls="account-menu"
        aria-label={`Account: ${session.user.display_name}`}
        onClick={() => {
          place();
          menu.toggle();
        }}
        className="flex w-full cursor-pointer items-center gap-2.5 rounded-lg border-0 bg-transparent px-1.5 py-1.5 text-start text-ink-muted hover:bg-raised hover:text-ink aria-expanded:bg-raised aria-expanded:text-ink"
      >
        <Avatar
          name={session.user.display_name}
          email={session.user.email_address}
          small
        />
        <span className="min-w-0 flex-1 truncate text-sm text-ink">
          {session.user.display_name}
        </span>
        <Icon name="switch" className="size-3.5 shrink-0 text-ink-subtle" />
      </button>
      <div
        ref={menu.ref}
        id="account-menu"
        popover="manual"
        className="fixed inset-auto m-0 w-68 origin-bottom-left overflow-hidden rounded-lg border border-line bg-canvas shadow-lg"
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
  );
};
