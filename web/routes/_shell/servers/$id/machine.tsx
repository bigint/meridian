import { createFileRoute } from "@tanstack/react-router";
import { ServerMachineView } from "@/views/shell/servers/id/machine/view";

export const Route = createFileRoute("/_shell/servers/$id/machine")({
  staticData: { title: "Machine · Server · Meridian" },
  component: ServerMachineView
});
