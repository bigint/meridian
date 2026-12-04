import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ProjectGeneralView } from "./view";

export const metadata: Metadata = {
  title: "General · Project settings · Meridian"
};

const ProjectGeneralPage = () => {
  return (
    <>
      <RecordTitle kind="project" tab="General settings" />
      <ProjectGeneralView />
    </>
  );
};

export default ProjectGeneralPage;
