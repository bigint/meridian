import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ProjectView } from "./view";

export const metadata: Metadata = { title: "Project · Meridian" };

const ProjectPage = () => {
  return (
    <>
      <RecordTitle kind="project" />
      <ProjectView />
    </>
  );
};

export default ProjectPage;
