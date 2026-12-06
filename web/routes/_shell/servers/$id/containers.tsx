import { createFileRoute } from "@tanstack/react-router";
import { ServerContainersView } from "@/views/shell/servers/id/containers/view";

export const Route = createFileRoute("/_shell/servers/$id/containers")({
  staticData: { title: "Containers · Server · Meridian" },
  component: ServerContainersView
});
