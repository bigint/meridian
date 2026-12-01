import type { IconName } from "./icon"

export type Place = {
  label: string
  href: string
  icon: IconName
  group: "main" | "manage" | "system"
}

// The places the sidebar links to, in order. There is no Jobs link.
export const PLACES: Place[] = [
  { label: "Board", href: "/", icon: "board", group: "main" },
  { label: "Map", href: "/map", icon: "map", group: "main" },
  { label: "Apps", href: "/apps", icon: "apps", group: "main" },
  { label: "Servers", href: "/servers", icon: "servers", group: "main" },
  { label: "Traffic", href: "/traffic", icon: "traffic", group: "main" },
  { label: "Activity", href: "/events", icon: "activity", group: "main" },
  { label: "Projects", href: "/projects", icon: "projects", group: "manage" },
  { label: "Agents", href: "/agents", icon: "agents", group: "manage" },
  { label: "Tunnels", href: "/tunnels", icon: "tunnels", group: "manage" },
  { label: "Secrets", href: "/secrets", icon: "secrets", group: "manage" },
  { label: "Settings", href: "/settings", icon: "settings", group: "system" },
]

// isCurrent says whether the link to href is the page at pathname: the Board
// owns / and /board, any other place owns its path and what is under it.
export function isCurrent(href: string, pathname: string): boolean {
  if (href === "/") return pathname === "/" || pathname === "/board"
  return pathname === href || pathname.startsWith(`${href}/`)
}

// placeFor returns the place a path belongs to, if any.
export function placeFor(pathname: string): Place | undefined {
  return PLACES.find((place) => isCurrent(place.href, pathname))
}
