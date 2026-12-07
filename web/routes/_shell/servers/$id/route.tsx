import { createFileRoute, Outlet } from "@tanstack/react-router";
import { ServerFrame } from "@/views/shell/servers/id/frame";

const Layout = () => {
  return (
    <ServerFrame>
      <Outlet />
    </ServerFrame>
  );
};

export const Route = createFileRoute("/_shell/servers/$id")({
  component: Layout
});
