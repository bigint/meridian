import { createFileRoute, Outlet } from "@tanstack/react-router";
import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useIdParam } from "@/lib/navigation";
import { useCan } from "@/lib/role";

const Layout = () => {
  // Only a Member or above deletes a project; everyone sets their own notifications.
  const sections: SettingsSection[] = [
    ["general", "General", "projects"],
    ["notifications", "Notifications", "bell"],
    ...(useCan("member")
      ? [["danger", "Danger zone", "trash"] satisfies SettingsSection]
      : [])
  ];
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
