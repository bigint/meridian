import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { GitHubCreated } from "@/views/shell/settings/github/created";

const Page = () => {
  return <GitHubCreated />;
};

export const Route = createFileRoute("/_shell/settings/github_/created")({
  staticData: { title: "GitHub · Settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
