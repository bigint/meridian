import { createFileRoute, Outlet } from "@tanstack/react-router";
import { AutoRefresh } from "@/components/auto-refresh";
import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useIdParam } from "@/lib/navigation";

// A service's settings sections, each a page of its own, in Railway's
// order; the first opens.
const sections: SettingsSection[] = [
  ["source", "Source", "git_host"],
  ["build", "Build", "build"],
  ["networking", "Networking", "traffic"],
  ["domains", "Domains", "globe"],
  ["deploy", "Deploy", "deploying"],
  ["danger", "Danger zone", "trash"]
];

// A service's settings: the section nav around every section. Saving a
// staged section stages it, and the banner above deploys what is staged.
const Layout = () => {
  return (
    <SettingsFrame
      base={`/services/${useIdParam()}/settings`}
      sections={sections}
      label="Service settings sections"
    >
      <AutoRefresh />
      <Outlet />
    </SettingsFrame>
  );
};

export const Route = createFileRoute("/_shell/services/$id/settings")({
  component: Layout
});
