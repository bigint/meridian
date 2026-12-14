import { createFileRoute } from "@tanstack/react-router";
import { NotificationsView } from "@/views/shell/settings/notifications/view";

export const Route = createFileRoute("/_shell/settings/notifications")({
  staticData: { title: "Notifications · Settings · Meridian" },
  component: NotificationsView
});
