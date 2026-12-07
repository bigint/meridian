import { createFileRoute, Outlet } from "@tanstack/react-router";
import { SettingsFrame } from "@/components/settings/layout";

const Layout = () => {
  return (
    <SettingsFrame>
      <Outlet />
    </SettingsFrame>
  );
};

export const Route = createFileRoute("/_shell/settings")({
  component: Layout
});
