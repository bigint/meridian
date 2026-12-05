import { createFileRoute } from "@tanstack/react-router";
import { CloudflareTab } from "@/components/integrations/tabs";
import { ShellNotFound } from "@/components/route-states";

const Page = () => {
  return <CloudflareTab />;
};

export const Route = createFileRoute("/_shell/settings/cloudflare")({
  staticData: { title: "Cloudflare · Settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
