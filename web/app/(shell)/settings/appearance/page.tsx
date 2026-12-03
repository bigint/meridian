import { redirect } from "next/navigation";

// The theme is chosen in the account menu now.
export default function SettingsAppearancePage(): never {
  redirect("/settings/account");
}
