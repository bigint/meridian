import { createFileRoute, Outlet } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { ProjectSettingsFrame } from "@/views/shell/projects/id/tabs/settings/frame";

// A project's settings: the section nav around every section.
const Layout = () => {
  return (
    <ProjectSettingsFrame>
      <Outlet />
    </ProjectSettingsFrame>
  );
};

export const Route = createFileRoute("/_shell/projects/$id/_tabs/settings")({
  component: Layout,
  notFoundComponent: ShellNotFound
});
