import type { Metadata } from "next";
import { CloudflareTab } from "@/components/integrations/tabs";

export const metadata: Metadata = { title: "Cloudflare · Settings · Meridian" };

const SettingsCloudflarePage = () => {
  return <CloudflareTab />;
};

export default SettingsCloudflarePage;
