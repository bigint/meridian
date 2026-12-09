import { createFileRoute, Outlet } from "@tanstack/react-router";
import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useIdParam } from "@/lib/navigation";

const sections: SettingsSection[] = [
  ["info", "Info", "info"],
  ["location", "Location", "pin"],
  ["edge", "Edge", "traffic"],
  ["danger", "Danger zone", "trash"]
];

const Layout = () => {
  return (
    <SettingsFrame
      base={`/servers/${useIdParam()}/settings`}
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
