import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ProjectDangerView } from "./view";

export const metadata: Metadata = {
  title: "Danger zone · Project settings · Meridian"
};

const ProjectDangerPage = () => {
  return (
    <>
      <RecordTitle kind="project" tab="Danger zone" />
      <ProjectDangerView />
    </>
  );
};

export default ProjectDangerPage;
