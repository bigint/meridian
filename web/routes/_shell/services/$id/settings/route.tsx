import { createFileRoute, Outlet } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { ServiceSettingsFrame } from "@/views/shell/services/id/settings/frame";

// A service's settings: the section nav around every section.
const Layout = () => {
  return (
    <ServiceSettingsFrame>
      <Outlet />
    </ServiceSettingsFrame>
  );
};

export const Route = createFileRoute("/_shell/services/$id/settings")({
  component: Layout,
  notFoundComponent: ShellNotFound
});
