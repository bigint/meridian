import { createFileRoute, Outlet } from "@tanstack/react-router";
import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useIdParam } from "@/lib/navigation";

// A server's settings sections, each a page of its own; the first opens.
const sections: SettingsSection[] = [
  ["location", "Location", "pin"],
  ["danger", "Danger zone", "trash"]
];

// A server's settings: the section nav around every section.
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
