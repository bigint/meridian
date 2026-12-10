import { createFileRoute } from "@tanstack/react-router";
import { ServerBuildsView } from "@/views/shell/servers/id/settings/builds/view";

export const Route = createFileRoute("/_shell/servers/$id/settings/builds")({
  staticData: { title: "Builds · Server settings · Meridian" },
  component: ServerBuildsView
});
