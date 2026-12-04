"use client";

import { usePathname } from "next/navigation";
import { Tabs } from "./tabs";

// A tab by its path under the base: "" is the base page itself.
export type PathTab = { path: string; label: string; count?: number };

// PathTabs are the tabs of one thing's pages, a server's or a project's,
// each a route under base. The one the address is in is marked, a page
// nested under a tab's path included.
export const PathTabs = ({
  label,
  base,
  tabs
}: {
  label: string;
  base: string;
  tabs: PathTab[];
}) => {
  const pathname = usePathname();
  const here = pathname === base ? "" : pathname.slice(base.length + 1);
  return (
    <Tabs
      label={label}
      tabs={tabs.map(({ path, label, count }) => ({
        href: path ? `${base}/${path}` : base,
        label,
        current: path
          ? here === path || here.startsWith(`${path}/`)
          : here === "",
        count
      }))}
    />
  );
};
