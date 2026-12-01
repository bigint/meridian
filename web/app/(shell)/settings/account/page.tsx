import { redirect } from "next/navigation"

// The Rails address of the same page.
export default function SettingsAccountPage(): never {
  redirect("/settings")
}
