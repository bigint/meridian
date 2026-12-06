import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { AboutView } from "@/views/shell/settings/about/view";

const Page = () => {
  return <AboutView />;
};

export const Route = createFileRoute("/_shell/settings/about")({
  staticData: { title: "About · Settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
