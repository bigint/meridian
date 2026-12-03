import type { IconName } from "./icon";

export type Place = {
  label: string;
  href: string;
  icon: IconName;
  group: "main" | "system";
};

// The places the sidebar links to, in order. There is no Jobs link. Count says
// which figure the sidebar shows beside the name.
export type Count = "projects" | "servers" | "silent";

export const PLACES: (Place & { count?: Count })[] = [
  { label: "Overview", href: "/", icon: "board", group: "main" },
  {
    label: "Projects",
    href: "/projects",
    icon: "projects",
    group: "main",
    count: "projects"
  },
  {
    label: "Servers",
    href: "/servers",
    icon: "servers",
    group: "main",
    count: "servers"
  },
  { label: "Traffic", href: "/traffic", icon: "traffic", group: "main" },
  { label: "Map", href: "/map", icon: "map", group: "main" },
  { label: "Activity", href: "/events", icon: "activity", group: "main" },
  {
    label: "Agents",
    href: "/agents",
    icon: "agents",
    group: "system",
    count: "silent"
  },
  {
    label: "Integrations",
    href: "/integrations",
    icon: "secrets",
    group: "system"
  },
  { label: "Settings", href: "/settings", icon: "settings", group: "system" }
];

// isCurrent says whether the link to href is the page at pathname: Overview
// owns / and /board, any other place owns its path and what is under it.
export function isCurrent(href: string, pathname: string): boolean {
  if (href === "/") return pathname === "/" || pathname === "/board";
  return pathname === href || pathname.startsWith(`${href}/`);
}

// placeFor returns the place a path belongs to, if any.
export function placeFor(pathname: string): Place | undefined {
  return PLACES.find((place) => isCurrent(place.href, pathname));
}
