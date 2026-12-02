import { signOut } from "@/app/(shell)/actions"
import type { User } from "@/lib/api/server"
import { Avatar } from "./avatar"
import { Icon } from "./icon"
import { Search } from "./search"
import { ThemeSwitch, type Theme } from "./theme-switch"
import { Button } from "@/components/ui/button"

// The person on the right, and on phones the button that opens the
// navigation drawer, with search on the left.
export function Topbar({
  user,
  version,
  theme,
}: {
  user: User
  version: string
  theme: Theme
}) {
  return (
    <div id="topbar" className="topbar">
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

      <Search />

      <div className="account">
        <button
          type="button"
          popoverTarget="account"
          className="account__button"
          aria-label={`Account: ${user.display_name}`}
        >
          <Avatar name={user.display_name} small />
          <span className="account__name">{user.display_name}</span>
          <Icon name="chevron" className="account__chevron" />
        </button>
        <div
          id="account"
          popover="auto"
          className="account__menu overflow-hidden rounded-lg border border-line bg-canvas shadow-lg"
        >
          <div className="account__who border-line p-3 not-first:border-t">
            <Avatar name={user.display_name} />
            <div className="min-w-0">
              <p className="truncate font-semibold">{user.display_name}</p>
              <p className="truncate text-xs text-ink-muted">
                {user.email_address}
              </p>
            </div>
          </div>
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
            <form action={signOut} className="block">
              <button
                type="submit"
                className="flex w-full cursor-pointer items-center gap-2 rounded-md border-0 bg-transparent px-2 py-1.5 text-start text-sm text-ink hover:bg-raised icons:size-4 icons:text-ink-muted"
              >
                <Icon name="sign_out" />
                Sign out
              </button>
            </form>
          </div>
          <p className="border-line p-3 text-xs text-ink-muted not-first:border-t">
            Meridian {version}
          </p>
        </div>
      </div>
    </div>
  )
}
