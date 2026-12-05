import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { EventsView } from "@/views/shell/events/view";

const Page = () => {
  return <EventsView />;
};

export const Route = createFileRoute("/_shell/events")({
  staticData: { title: "Activity · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
