"use client"

import Link from "next/link"
import { usePathname } from "next/navigation"
import { useEffect, useRef, useState } from "react"
import { Icon } from "./icon"
import { PLACES, isCurrent, type Place } from "./places"

export { PLACES, isCurrent }

function PlaceLink({ place, pathname }: { place: Place; pathname: string }) {
  return (
    <Link
      href={place.href}
      className="sidebar__link"
      data-tooltip={place.label}
      aria-current={isCurrent(place.href, pathname) ? "page" : undefined}
    >
      <Icon name={place.icon} />
      <span className="sidebar__label">{place.label}</span>
    </Link>
  )
}

// saveCollapsed shows the sidebar collapsed or expanded, and remembers it.
function saveCollapsed(from: HTMLElement | null, collapsed: boolean) {
  from?.closest("[data-shell]")?.toggleAttribute("data-collapsed", collapsed)
  document.cookie = `sidebar=${collapsed ? "collapsed" : "expanded"}; path=/; max-age=31536000; SameSite=Lax`
}

// The navigation. A drawer on phones; from 64rem up a sidebar that the toggle
// collapses to a rail of icons. The choice is a cookie, so the server renders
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

  const label = collapsed ? "Expand sidebar" : "Collapse sidebar"
  const inGroup = (group: Place["group"]) =>
    PLACES.filter((place) => place.group === group)

  return (
    <aside
      ref={drawer}
      id="sidebar"
      className="sidebar"
      popover="auto"
      aria-label="Navigation"
    >
      <div className="sidebar__inner">
        <Link href="/" className="sidebar__brand" data-tooltip="Meridian">
          <Icon name="logo" className="txt-accent" size={24} />
          <span className="sidebar__brand-name">Meridian</span>
        </Link>

        <nav className="sidebar__nav" aria-label="Main">
          {inGroup("main").map((place) => (
            <PlaceLink key={place.href} place={place} pathname={pathname} />
          ))}
        </nav>

        <nav className="sidebar__nav" aria-label="Manage">
          <p className="sidebar__heading">Manage</p>
          {inGroup("manage").map((place) => (
            <PlaceLink key={place.href} place={place} pathname={pathname} />
          ))}
        </nav>

        <div className="sidebar__foot">
          <nav className="sidebar__nav" aria-label="System">
            {inGroup("system").map((place) => (
              <PlaceLink key={place.href} place={place} pathname={pathname} />
            ))}
          </nav>
          <button
            ref={toggle}
            type="button"
            className="sidebar__toggle"
            onClick={flip}
            aria-label={label}
            aria-expanded={!collapsed}
            data-tooltip={label}
          >
            <Icon name="collapse" className="sidebar__when-expanded" />
            <Icon name="expand" className="sidebar__when-collapsed" />
            <span className="sidebar__label">{label}</span>
          </button>
        </div>
      </div>
    </aside>
  )
}
