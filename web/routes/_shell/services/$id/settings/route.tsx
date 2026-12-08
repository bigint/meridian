import { createFileRoute, Outlet } from "@tanstack/react-router";
import { AutoRefresh } from "@/components/auto-refresh";
import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useIdParam } from "@/lib/navigation";

const sections: SettingsSection[] = [
  ["source", "Source", "git_host"],
  ["build", "Build", "build"],
  ["networking", "Networking", "traffic"],
  ["domains", "Domains", "globe"],
  ["deploy", "Deploy", "deploying"],
  ["danger", "Danger zone", "trash"]
];

const Layout = () => {
  return (
    <SettingsFrame
      base={`/services/${useIdParam()}/settings`}
      sections={sections}
      label="Service settings sections"
    >
      <AutoRefresh topics={[`service:${useIdParam()}`, "settings"]} />
      <Outlet />
    </SettingsFrame>
  );
};

export const Route = createFileRoute("/_shell/services/$id/settings")({
  component: Layout
});
