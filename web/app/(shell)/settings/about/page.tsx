import type { Metadata } from "next";
import { AboutView } from "./view";

export const metadata: Metadata = { title: "About · Settings · Meridian" };

const SettingsAboutPage = () => {
  return <AboutView />;
};

export default SettingsAboutPage;
