import type { Metadata } from "next";
import { ProjectsView } from "./view";

export const metadata: Metadata = { title: "Projects · Meridian" };

const ProjectsPage = () => {
  return <ProjectsView />;
};

export default ProjectsPage;
