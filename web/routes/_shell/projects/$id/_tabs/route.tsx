import { createFileRoute, Outlet } from "@tanstack/react-router";
import { ProjectFrame } from "@/components/projects/frame";

const Layout = () => {
  return (
    <ProjectFrame>
      <Outlet />
    </ProjectFrame>
  );
};

export const Route = createFileRoute("/_shell/projects/$id/_tabs")({
  component: Layout
});
