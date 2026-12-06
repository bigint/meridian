import { createFileRoute } from "@tanstack/react-router";
import { GitHubTab } from "@/components/integrations/tabs";
import { ShellNotFound } from "@/components/route-states";

const Page = () => {
  return <GitHubTab />;
};

export const Route = createFileRoute("/_shell/settings/github")({
  staticData: { title: "GitHub · Settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
