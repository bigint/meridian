import type { Metadata } from "next";
import { AccountView } from "./view";

export const metadata: Metadata = { title: "Account · Settings · Meridian" };

export default function SettingsAccountPage() {
  return <AccountView />;
}
