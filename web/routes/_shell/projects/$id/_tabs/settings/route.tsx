import { createFileRoute, Outlet } from "@tanstack/react-router";
import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useIdParam } from "@/lib/navigation";

// A project's settings sections, each a page of its own; the first opens.
const sections: SettingsSection[] = [
  ["general", "General", "projects"],
  ["danger", "Danger zone", "trash"]
];

// A project's settings: the section nav around every section.
const Layout = () => {
  return (
    <SettingsFrame
      base={`/projects/${useIdParam()}/settings`}
      sections={sections}
      label="Project settings sections"
    >
      <Outlet />
    </SettingsFrame>
  );
};

export const Route = createFileRoute("/_shell/projects/$id/_tabs/settings")({
  component: Layout
});
