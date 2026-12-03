import type { Metadata } from "next";
import { AccountView } from "./view";

export const metadata: Metadata = { title: "Account · Settings · Meridian" };

const SettingsAccountPage = () => {
  return <AccountView />;
};

export default SettingsAccountPage;
