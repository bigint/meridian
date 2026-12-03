import type { Metadata } from "next";
import { GitHubTab } from "@/components/integrations/tabs";

export const metadata: Metadata = { title: "GitHub · Settings · Meridian" };

const SettingsGitHubPage = () => {
  return <GitHubTab />;
};

export default SettingsGitHubPage;
