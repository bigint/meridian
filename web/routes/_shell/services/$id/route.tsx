import { createFileRoute, Outlet } from "@tanstack/react-router";
import { ServiceFrame } from "@/views/shell/services/id/frame";

const Layout = () => {
  return (
    <ServiceFrame>
      <Outlet />
    </ServiceFrame>
  );
};

export const Route = createFileRoute("/_shell/services/$id")({
  component: Layout
});
