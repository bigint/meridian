import { redirect } from "next/navigation";

// The theme is chosen in the account menu now.
const SettingsAppearancePage = (): never => {
  redirect("/settings/account");
};

export default SettingsAppearancePage;
