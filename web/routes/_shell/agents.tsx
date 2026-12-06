import { createFileRoute } from "@tanstack/react-router";
import { AgentsView } from "@/views/shell/agents/view";

export const Route = createFileRoute("/_shell/agents")({
  staticData: { title: "Agents · Meridian" },
  component: AgentsView
});
