import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { HubView } from "@/views/shell/settings/hub/view";

const Page = () => {
  return <HubView />;
};

export const Route = createFileRoute("/_shell/settings/hub")({
  staticData: { title: "Location · Settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
