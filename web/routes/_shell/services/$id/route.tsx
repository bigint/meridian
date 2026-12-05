import { createFileRoute, Outlet } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { ServiceFrame } from "@/views/shell/services/id/frame";

// One service's pages: its header and tabs around each.
const Layout = () => {
  return (
    <ServiceFrame>
      <Outlet />
    </ServiceFrame>
  );
};

export const Route = createFileRoute("/_shell/services/$id")({
  component: Layout,
  notFoundComponent: ShellNotFound
});
