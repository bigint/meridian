import type { IconName } from "./icon";

export type Place = {
  label: string;
  href: string;
  icon: IconName;
};

// The places the sidebar links to, in order. There is no Jobs link. Count says
// which figure the sidebar shows beside the name.
export type Count = "projects" | "deployments" | "servers" | "silent";

export const PLACES: (Place & { count?: Count })[] = [
  { label: "Overview", href: "/", icon: "board" },
  {
    label: "Projects",
    href: "/projects",
    icon: "projects",
    count: "projects"
  },
  {
    label: "Deployments",
    href: "/deployments",
    icon: "deployments",
    count: "deployments"
  },
  {
    label: "Servers",
    href: "/servers",
    icon: "servers",
    count: "servers"
  },
  { label: "Traffic", href: "/traffic", icon: "traffic" },
  { label: "Map", href: "/map", icon: "map" },
  {
    label: "Agents",
    href: "/agents",
    icon: "agents",
    count: "silent"
  },
  { label: "Settings", href: "/settings", icon: "settings" }
];

// isCurrent says whether the link to href is the page at pathname: Overview
// owns / alone, any other place owns its path and what is under it.
export const isCurrent = (href: string, pathname: string): boolean => {
  if (href === "/") return pathname === "/";
  return pathname === href || pathname.startsWith(`${href}/`);
};

// placeFor returns the place a path belongs to, if any.
export const placeFor = (pathname: string): Place | undefined => {
  return PLACES.find((place) => isCurrent(place.href, pathname));
};
