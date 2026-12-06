import { createFileRoute } from "@tanstack/react-router";
import { ServerDangerView } from "@/views/shell/servers/id/settings/danger/view";

export const Route = createFileRoute("/_shell/servers/$id/settings/danger")({
  staticData: { title: "Danger zone · Server settings · Meridian" },
  component: ServerDangerView
});
