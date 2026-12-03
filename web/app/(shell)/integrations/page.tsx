import { redirect } from "next/navigation";

// Integrations moved into Settings: GitHub and Cloudflare are tabs there.
const IntegrationsPage = (): never => {
  redirect("/settings/github");
};

export default IntegrationsPage;
