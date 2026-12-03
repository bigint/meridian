import { redirect } from "next/navigation";

// Integrations moved into Settings: GitHub and Cloudflare are tabs there.
export default function IntegrationsPage(): never {
  redirect("/settings/github");
}
