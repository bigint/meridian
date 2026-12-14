import { createFileRoute, Outlet } from "@tanstack/react-router";
import { SettingsFrame } from "@/components/settings/layout";

const Layout = () => {
  return (
    <div data-wide="">
      <SettingsFrame>
        <Outlet />
      </SettingsFrame>
    </div>
  );
};

export const Route = createFileRoute("/_shell/settings")({
  component: Layout
});
