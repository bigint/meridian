import type { IconName } from "./icon";

export type Place = {
  label: string;
  href: string;
  icon: IconName;
};

export type Count = "projects" | "deployments" | "servers";

// Admin places show only to admins and owners.
export const PLACES: (Place & { count?: Count; admin?: true })[] = [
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
  { label: "Users", href: "/users", icon: "users", admin: true },
  { label: "Audit log", href: "/audit", icon: "audit", admin: true },
  { label: "Settings", href: "/settings", icon: "settings" }
];

export const isCurrent = (href: string, pathname: string): boolean => {
  if (href === "/") return pathname === "/";
  return pathname === href || pathname.startsWith(`${href}/`);
};

export const placeFor = (pathname: string): Place | undefined => {
  return PLACES.find((place) => isCurrent(place.href, pathname));
};
