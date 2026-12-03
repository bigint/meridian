import type { Metadata } from "next";
import { ProjectView } from "./view";

export const metadata: Metadata = { title: "Project · Meridian" };

const ProjectPage = () => {
  return <ProjectView />;
};

export default ProjectPage;
