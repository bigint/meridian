import { createFileRoute } from "@tanstack/react-router";
import { GitHubTab } from "@/components/integrations/github";

export const Route = createFileRoute("/_shell/settings/github")({
  staticData: { title: "GitHub · Settings · Meridian" },
  component: GitHubTab
});
