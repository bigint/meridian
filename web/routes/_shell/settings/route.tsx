import { createFileRoute, Outlet } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { SettingsFrame } from "@/components/settings/layout";

// Settings: the section nav around every section, each section a page of
// its own.
const Layout = () => {
  return (
    <SettingsFrame>
      <Outlet />
    </SettingsFrame>
  );
};

export const Route = createFileRoute("/_shell/settings")({
  component: Layout,
  notFoundComponent: ShellNotFound
});
