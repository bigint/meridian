import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ProjectActivityView } from "./view";

export const metadata: Metadata = { title: "Activity · Project · Meridian" };

const ProjectActivityPage = () => {
  return (
    <>
      <RecordTitle kind="project" tab="Activity" />
      <ProjectActivityView />
    </>
  );
};

export default ProjectActivityPage;
