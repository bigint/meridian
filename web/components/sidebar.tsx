"use client"

import Link from "next/link"
import { usePathname } from "next/navigation"
import { useEffect, useRef, useState } from "react"
import { Icon } from "./icon"
import { PLACES, isCurrent, type Place } from "./places"
import { cx } from "@/lib/cx"

export { PLACES, isCurrent }

// A link or the toggle. Collapsed to the rail (lg:collapsed:), each is a
// square icon; its name stays for screen readers and shows as a tooltip (the
// shell exception in app.css switches the tooltips on).
const item =
  "items-center gap-3 rounded-lg px-2.5 py-2 text-sm text-ink-muted icons:size-4.5 hover:bg-raised hover:text-ink lg:collapsed:size-10 lg:collapsed:justify-center lg:collapsed:p-0"
const label = "min-w-0 flex-1 truncate lg:collapsed:sr-only"

function PlaceLink({ place, pathname }: { place: Place; pathname: string }) {
  return (
    <Link
      href={place.href}
      className={cx(
        item,
        "relative flex aria-[current=page]:bg-accent-soft aria-[current=page]:font-medium aria-[current=page]:text-accent",
      )}
      data-tooltip={place.label}
      aria-current={isCurrent(place.href, pathname) ? "page" : undefined}
    >
      <Icon name={place.icon} />
      <span className={label}>{place.label}</span>
    </Link>
  )
}

// saveCollapsed shows the sidebar collapsed or expanded, and remembers it.
function saveCollapsed(from: HTMLElement | null, collapsed: boolean) {
  from?.closest("[data-shell]")?.toggleAttribute("data-collapsed", collapsed)
  document.cookie = `sidebar=${collapsed ? "collapsed" : "expanded"}; path=/; max-age=31536000; SameSite=Lax`
}

// The navigation. A drawer on phones (a popover); from 64rem up a sidebar that
// the toggle collapses to a rail of icons. The drawer's backdrop and the rail's
// width are the shell exception in app.css. The choice is a cookie, so the server renders
// the same width on the next page with no flicker.
export function Sidebar({ collapsed: initial }: { collapsed: boolean }) {
  const pathname = usePathname()
  const [collapsed, setCollapsed] = useState(initial)
  const toggle = useRef<HTMLButtonElement>(null)
  const drawer = useRef<HTMLElement>(null)

  // The sidebar outlives navigation, so the phone drawer has to be closed
  // by hand once a place has been picked.
  useEffect(() => {
    const el = drawer.current
    if (el?.matches(":popover-open")) el.hidePopover()
  }, [pathname])

  function flip() {
    const next = !collapsed
    saveCollapsed(toggle.current, next)
    setCollapsed(next)
  }

  const toggleLabel = collapsed ? "Expand sidebar" : "Collapse sidebar"
  const inGroup = (group: Place["group"]) =>
    PLACES.filter((place) => place.group === group)

  return (
    <aside
      ref={drawer}
      id="sidebar"
      className="fixed inset-y-0 start-0 z-40 h-svh w-64 overflow-y-auto border-e border-line bg-surface lg:sticky lg:top-0 lg:z-auto lg:block lg:w-auto lg:max-w-none"
      popover="auto"
      aria-label="Navigation"
    >
      <div className="flex h-full flex-col gap-1 p-3 lg:collapsed:items-center">
        <Link
          href="/"
          className="mb-3 flex items-center gap-2 px-2.5 text-sm font-semibold lg:collapsed:px-0"
          data-tooltip="Meridian"
        >
          <Icon name="logo" className="text-accent" size={24} />
          <span className="lg:collapsed:sr-only">Meridian</span>
        </Link>

        <nav className="flex flex-col gap-1" aria-label="Main">
          {inGroup("main").map((place) => (
            <PlaceLink key={place.href} place={place} pathname={pathname} />
          ))}
        </nav>

        <nav
          className="mt-3 flex flex-col gap-1 border-t border-line pt-3"
          aria-label="Manage"
        >
          <p className="px-2.5 pb-1 text-xs font-semibold tracking-wider text-ink-muted uppercase lg:collapsed:sr-only">
            Manage
          </p>
          {inGroup("manage").map((place) => (
            <PlaceLink key={place.href} place={place} pathname={pathname} />
          ))}
        </nav>

        <div className="mt-auto flex flex-col gap-1 pt-3">
          <nav className="flex flex-col gap-1" aria-label="System">
            {inGroup("system").map((place) => (
              <PlaceLink key={place.href} place={place} pathname={pathname} />
            ))}
          </nav>
          <button
            ref={toggle}
            type="button"
            className={cx(
              item,
              "hidden cursor-pointer border-0 bg-transparent text-start lg:flex",
            )}
            onClick={flip}
            aria-label={toggleLabel}
            aria-expanded={!collapsed}
            data-tooltip={toggleLabel}
          >
            <Icon name="collapse" className="lg:collapsed:hidden" />
            <Icon name="expand" className="hidden lg:collapsed:block" />
            <span className={label}>{toggleLabel}</span>
          </button>
        </div>
      </div>
    </aside>
  )
}
