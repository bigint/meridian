import { createFileRoute } from "@tanstack/react-router";
import { ProjectGeneralView } from "@/views/shell/projects/id/tabs/settings/general/view";

export const Route = createFileRoute(
  "/_shell/projects/$id/_tabs/settings/general"
)({
  staticData: { title: "General · Project settings · Meridian" },
  component: ProjectGeneralView
});
