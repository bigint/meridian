import { createFileRoute } from "@tanstack/react-router";
import { ProjectNotificationsView } from "@/views/shell/projects/id/tabs/settings/notifications/view";

export const Route = createFileRoute(
  "/_shell/projects/$id/_tabs/settings/notifications"
)({
  staticData: { title: "Notifications · Project settings · Meridian" },
  component: ProjectNotificationsView
});
