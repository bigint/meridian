import type { IconName } from "./icon";

export type Place = {
  label: string;
  href: string;
  icon: IconName;
};

// The places the sidebar links to, in order. There is no Jobs link. Count says
// which figure the sidebar shows beside the name.
export type Count = "projects" | "servers" | "silent";

export const PLACES: (Place & { count?: Count })[] = [
  { label: "Overview", href: "/", icon: "board" },
  {
    label: "Projects",
    href: "/projects",
    icon: "projects",
    count: "projects"
  },
  {
    label: "Servers",
    href: "/servers",
    icon: "servers",
    count: "servers"
  },
  { label: "Traffic", href: "/traffic", icon: "traffic" },
  { label: "Map", href: "/map", icon: "map" },
  { label: "Activity", href: "/events", icon: "activity" },
  {
    label: "Agents",
    href: "/agents",
    icon: "agents",
    count: "silent"
  },
  { label: "Settings", href: "/settings", icon: "settings" }
];

// isCurrent says whether the link to href is the page at pathname: Overview
// owns / and /board, any other place owns its path and what is under it.
export const isCurrent = (href: string, pathname: string): boolean => {
  if (href === "/") return pathname === "/" || pathname === "/board";
  return pathname === href || pathname.startsWith(`${href}/`);
};

// placeFor returns the place a path belongs to, if any.
export const placeFor = (pathname: string): Place | undefined => {
  return PLACES.find((place) => isCurrent(place.href, pathname));
};
