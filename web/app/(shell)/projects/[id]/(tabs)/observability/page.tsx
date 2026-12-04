import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ObservabilityView } from "./view";

export const metadata: Metadata = {
  title: "Observability · Project · Meridian"
};

const ProjectObservabilityPage = () => {
  return (
    <>
      <RecordTitle kind="project" tab="Observability" />
      <ObservabilityView />
    </>
  );
};

export default ProjectObservabilityPage;
