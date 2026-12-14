import { createFileRoute, Outlet } from "@tanstack/react-router";
import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useCan } from "@/lib/role";
import { useServer } from "@/views/shell/servers/id/frame";

const Layout = () => {
  const server = useServer();
  const admin = useCan("admin");
  const sections: SettingsSection[] = [
    ["info", "Info", "info"],
    ["location", "Location", "pin"],
    ...(server.roles.includes("builder")
      ? [["builds", "Builds", "build"] satisfies SettingsSection]
      : []),
    ...(server.roles.includes("node")
      ? [["edge", "Edge", "traffic"] satisfies SettingsSection]
      : []),
    // Only an Admin removes a server.
    ...(admin
      ? [["danger", "Danger zone", "trash"] satisfies SettingsSection]
      : [])
  ];
  return (
    <SettingsFrame
      base={`/servers/${server.id}/settings`}
      sections={sections}
      label="Server settings sections"
    >
      <Outlet />
    </SettingsFrame>
  );
};

export const Route = createFileRoute("/_shell/servers/$id/settings")({
  component: Layout
});
