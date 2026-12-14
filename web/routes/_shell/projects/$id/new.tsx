import { createFileRoute } from "@tanstack/react-router";
import { NewServiceView } from "@/views/shell/projects/id/new/view";

export const Route = createFileRoute("/_shell/projects/$id/new")({
  staticData: { title: "Add service · Meridian" },
  component: NewServiceView
});
