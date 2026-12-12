import type { IconName } from "./icon";

export interface Place {
  label: string;
  href: string;
  icon: IconName;
}

export type Count = "projects" | "deployments" | "servers";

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
  { label: "Settings", href: "/settings", icon: "settings" }
];

export const isCurrent = (href: string, pathname: string): boolean => {
  if (href === "/") return pathname === "/";
  return pathname === href || pathname.startsWith(`${href}/`);
};

export const placeFor = (pathname: string): Place | undefined => {
  return PLACES.find((place) => isCurrent(place.href, pathname));
};
