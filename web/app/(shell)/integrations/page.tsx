import type { Metadata } from "next";
import { IntegrationsView } from "./view";

export const metadata: Metadata = { title: "Integrations · Meridian" };

export default function IntegrationsPage() {
  return <IntegrationsView />;
}
