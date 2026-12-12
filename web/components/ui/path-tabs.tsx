import { usePathname } from "@/lib/navigation";
import { Tabs } from "./tabs";

export interface PathTab {
  path: string;
  label: string;
  count?: number;
}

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
