import { createFileRoute, redirect } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceView } from "@/views/shell/services/id/view";

// The tabs that were ?tab= of this page before each had its own.
const moved = {
  metrics: "/services/$id/metrics",
  variables: "/services/$id/variables",
  settings: "/services/$id/settings",
  logs: "/services/$id/logs"
} as const;

const isMoved = (tab: unknown): tab is keyof typeof moved => {
  return typeof tab === "string" && Object.hasOwn(moved, tab);
};

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" />
      <ServiceView />
    </>
  );
};

export const Route = createFileRoute("/_shell/services/$id/")({
  staticData: { title: "Service · Meridian" },
  beforeLoad: ({ params, search }) => {
    const { tab } = search as { tab?: unknown };
    if (isMoved(tab)) throw redirect({ to: moved[tab], params });
  },
  component: Page,
  notFoundComponent: ShellNotFound
});
