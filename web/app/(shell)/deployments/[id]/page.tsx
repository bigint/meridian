import type { Metadata } from "next";
import { DeploymentView } from "./view";

export const metadata: Metadata = { title: "Deployment · Meridian" };

const DeploymentPage = () => {
  return <DeploymentView />;
};

export default DeploymentPage;
