import type { Metadata } from "next";
import { ObservabilityView } from "./view";

export const metadata: Metadata = {
  title: "Observability · Settings · Meridian"
};

const SettingsObservabilityPage = () => {
  return <ObservabilityView />;
};

export default SettingsObservabilityPage;
