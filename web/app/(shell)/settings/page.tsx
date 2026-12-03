import { redirect } from "next/navigation";

// Settings opens on its first tab.
const SettingsPage = (): never => {
  redirect("/settings/account");
};

export default SettingsPage;
