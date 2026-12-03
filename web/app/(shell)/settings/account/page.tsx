import { redirect } from "next/navigation";

// The address of the same page before v0.2.0.
export default function SettingsAccountPage(): never {
  redirect("/settings");
}
