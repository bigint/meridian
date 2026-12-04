import type { Metadata } from "next";
import { ProjectDangerView } from "./view";

export const metadata: Metadata = {
  title: "Danger zone · Project settings · Meridian"
};

const ProjectDangerPage = () => {
  return <ProjectDangerView />;
};

export default ProjectDangerPage;
