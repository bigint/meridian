import type { Metadata } from "next";
import { ObservabilityView } from "./view";

export const metadata: Metadata = {
  title: "Observability · Settings · Meridian"
};

export default function SettingsObservabilityPage() {
  return <ObservabilityView />;
}
