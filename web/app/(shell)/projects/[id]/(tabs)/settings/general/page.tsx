import type { Metadata } from "next";
import { ProjectGeneralView } from "./view";

export const metadata: Metadata = {
  title: "General · Project settings · Meridian"
};

const ProjectGeneralPage = () => {
  return <ProjectGeneralView />;
};

export default ProjectGeneralPage;
