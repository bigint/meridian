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
        <div id="account" popover="auto" className="menu account__menu">
          <div className="menu__section account__who">
            <Avatar name={user.display_name} />
            <div className="min-w-0">
              <p className="txt-strong truncate">{user.display_name}</p>
              <p className="txt-small txt-muted truncate">
                {user.email_address}
              </p>
            </div>
          </div>
          <div
            className="menu__section"
            role="group"
            aria-labelledby="theme-label"
          >
            <p id="theme-label" className="menu__label">
              Theme
            </p>
            <ThemeSwitch theme={theme} />
          </div>
          <div className="menu__section">
            <form action={signOut} className="block">
              <button type="submit" className="menu__item">
                <Icon name="sign_out" />
                Sign out
              </button>
            </form>
          </div>
          <p className="menu__section txt-small txt-muted">
            Meridian {version}
          </p>
        </div>
      </div>
    </div>
  )
}
