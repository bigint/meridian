import { createFileRoute, Outlet } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { ServerSettingsFrame } from "@/views/shell/servers/id/settings/frame";

// A server's settings: the section nav around every section.
const Layout = () => {
  return (
    <ServerSettingsFrame>
      <Outlet />
    </ServerSettingsFrame>
  );
};

export const Route = createFileRoute("/_shell/servers/$id/settings")({
  component: Layout,
  notFoundComponent: ShellNotFound
});
