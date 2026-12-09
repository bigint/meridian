import { createFileRoute } from "@tanstack/react-router";
import { ServerInfoView } from "@/views/shell/servers/id/settings/info/view";

export const Route = createFileRoute("/_shell/servers/$id/settings/info")({
  staticData: { title: "Info · Server settings · Meridian" },
  component: ServerInfoView
});
