import { createFileRoute } from "@tanstack/react-router";
import { EdgeView } from "@/views/shell/settings/edge/view";

export const Route = createFileRoute("/_shell/settings/edge")({
  staticData: { title: "Edge · Settings · Meridian" },
  component: EdgeView
});
