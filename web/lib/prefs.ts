import { create } from "zustand";
import { persist } from "zustand/middleware";
import type { Range } from "@/components/charts/format";
import type { RangeKey } from "@/components/explorer/model";
import type { Filter as LogFilter } from "@/components/logs/model";
import type { Class } from "@/components/traffic/requests";
import type { Filter as DeploymentFilter } from "@/views/shell/services/id/deployments";

export type Theme = "light" | "dark" | null;

// Choices kept in this browser, so they stay picked across visits.
interface Prefs {
  theme: Theme;
  chartRange: Range;
  explorerRange: Exclude<RangeKey, "custom">;
  logLevel: LogFilter["level"];
  logStream: LogFilter["stream"];
  logWrap: boolean;
  requestClass: Class;
  deploymentFilter: DeploymentFilter;
  metricsSplit: boolean;
  sidebarCollapsed: boolean;
}

type Store = Prefs & {
  setPref: <K extends keyof Prefs>(key: K, value: Prefs[K]) => void;
};

export const usePrefs = create<Store>()(
  persist(
    (set) => ({
      theme: null,
      chartRange: "24h",
      explorerRange: "15m",
      logLevel: "all",
      logStream: "both",
      logWrap: false,
      requestClass: "all",
      deploymentFilter: "all",
      metricsSplit: false,
      sidebarCollapsed: false,
      setPref: (key, value) => set({ [key]: value })
    }),
    { name: "meridian:prefs", version: 1 }
  )
);

// The chosen theme goes on <html data-theme>; none leaves the system's.
// main.tsx calls it before the first render, then on every change.
export const applyTheme = ({ theme }: { theme: Theme }) => {
  const root = document.documentElement;
  if (theme === null) delete root.dataset.theme;
  else root.dataset.theme = theme;
};
