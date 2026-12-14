import { createFileRoute } from "@tanstack/react-router";
import { AddServerView } from "@/views/shell/servers/add/view";

export const Route = createFileRoute("/_shell/servers/add")({
  staticData: { title: "Add server · Meridian" },
  component: AddServerView
});
