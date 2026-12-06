import { createFileRoute } from "@tanstack/react-router";
import { DatabaseView } from "@/views/shell/settings/database/view";

export const Route = createFileRoute("/_shell/settings/database")({
  staticData: { title: "Database · Settings · Meridian" },
  component: DatabaseView
});
