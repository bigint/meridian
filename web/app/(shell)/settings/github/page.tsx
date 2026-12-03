import { redirect } from "next/navigation";

// GitHub moved to Integrations.
export default function SettingsGitHubPage(): never {
  redirect("/integrations/github");
}
