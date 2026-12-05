import type { Metadata } from "next";
import { HubView } from "./view";

export const metadata: Metadata = {
  title: "Location · Settings · Meridian"
};

const SettingsHubPage = () => {
  return <HubView />;
};

export default SettingsHubPage;
