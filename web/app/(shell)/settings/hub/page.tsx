import type { Metadata } from "next";
import { HubView } from "./view";

export const metadata: Metadata = {
  title: "Meridian's location · Settings · Meridian"
};

const SettingsHubPage = () => {
  return <HubView />;
};

export default SettingsHubPage;
