import type { Metadata } from "next";
import { CloudflareTab } from "@/components/integrations/tabs";

export const metadata: Metadata = { title: "Cloudflare · Settings · Meridian" };

export default function SettingsCloudflarePage() {
  return <CloudflareTab />;
}
