import type { Metadata } from "next";
import { AboutView } from "./view";

export const metadata: Metadata = { title: "About · Settings · Meridian" };

export default function SettingsAboutPage() {
  return <AboutView />;
}
