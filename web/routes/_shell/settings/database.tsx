import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { DatabaseView } from "@/views/shell/settings/database/view";

const Page = () => {
  return <DatabaseView />;
};

export const Route = createFileRoute("/_shell/settings/database")({
  staticData: { title: "Database · Settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
