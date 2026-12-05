import { createFileRoute, Outlet } from "@tanstack/react-router";
import { ProjectFrame } from "@/components/projects/frame";
import { ShellNotFound } from "@/components/route-states";

// One project's pages: its header and tabs around each. Adding a service
// is a page of its own, outside them.
const Layout = () => {
  return (
    <ProjectFrame>
      <Outlet />
    </ProjectFrame>
  );
};

export const Route = createFileRoute("/_shell/projects/$id/_tabs")({
  component: Layout,
  notFoundComponent: ShellNotFound
});
