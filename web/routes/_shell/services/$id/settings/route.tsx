import { createFileRoute, Outlet } from "@tanstack/react-router";
import { AutoRefresh } from "@/components/auto-refresh";
import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useIdParam } from "@/lib/navigation";
import { useCan } from "@/lib/role";

const sections: SettingsSection[] = [
  ["source", "Source", "git_host"],
  ["build", "Build", "build"],
  ["networking", "Networking", "traffic"],
  ["domains", "Domains", "globe"],
  ["deploy", "Deploy", "deploying"]
];

const Layout = () => {
  const writes = useCan("member");
  // Only a Member or above moves or deletes a service.
  const shown: SettingsSection[] = writes
    ? [...sections, ["danger", "Danger zone", "trash"]]
    : sections;
  return (
    <SettingsFrame
      base={`/services/${useIdParam()}/settings`}
      sections={shown}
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
