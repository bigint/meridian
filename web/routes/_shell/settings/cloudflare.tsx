import { createFileRoute } from "@tanstack/react-router";
import { CloudflareTab } from "@/components/integrations/tabs";

export const Route = createFileRoute("/_shell/settings/cloudflare")({
  staticData: { title: "Cloudflare · Settings · Meridian" },
  component: CloudflareTab
});
