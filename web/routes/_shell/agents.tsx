import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { AgentsView } from "@/views/shell/agents/view";

const Page = () => {
  return <AgentsView />;
};

export const Route = createFileRoute("/_shell/agents")({
  staticData: { title: "Agents · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
