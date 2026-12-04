import type { Metadata } from "next";
import { ObservabilityView } from "./view";

export const metadata: Metadata = {
  title: "Observability · Project · Meridian"
};

const ProjectObservabilityPage = () => {
  return <ObservabilityView />;
};

export default ProjectObservabilityPage;
