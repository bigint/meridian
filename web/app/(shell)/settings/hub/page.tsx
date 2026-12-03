import type { Metadata } from "next";
import { HubView } from "./view";

export const metadata: Metadata = { title: "Hub · Settings · Meridian" };

export default function SettingsHubPage() {
  return <HubView />;
}
