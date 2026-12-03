import type { Metadata } from "next";
import { ObservabilityView } from "./view";

export const metadata: Metadata = { title: "Observability · Meridian" };

export default function ProjectObservabilityPage() {
  return <ObservabilityView />;
}
