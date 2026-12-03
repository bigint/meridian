import type { Metadata } from "next";
import { CloudflareView } from "./view";

export const metadata: Metadata = { title: "Cloudflare · Meridian" };

export default function CloudflarePage() {
  return <CloudflareView />;
}
