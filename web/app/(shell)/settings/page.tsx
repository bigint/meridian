import type { Metadata } from "next";
import { SettingsView } from "./view";

export const metadata: Metadata = { title: "Settings · Meridian" };

export default function SettingsPage() {
  return <SettingsView />;
}
