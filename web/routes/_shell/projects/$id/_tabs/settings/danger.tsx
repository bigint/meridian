import { createFileRoute } from "@tanstack/react-router";
import { ProjectDangerView } from "@/views/shell/projects/id/tabs/settings/danger/view";

export const Route = createFileRoute(
  "/_shell/projects/$id/_tabs/settings/danger"
)({
  staticData: { title: "Danger zone · Project settings · Meridian" },
  component: ProjectDangerView
});
