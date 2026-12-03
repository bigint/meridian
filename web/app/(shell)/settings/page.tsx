import { redirect } from "next/navigation";

// Settings opens on its first tab.
export default function SettingsPage(): never {
  redirect("/settings/account");
}
