import { createFileRoute } from "@tanstack/react-router";
import { ServerView } from "@/views/shell/servers/id/view";

export const Route = createFileRoute("/_shell/servers/$id/")({
  staticData: { title: "Server · Meridian" },
  component: ServerView
});
