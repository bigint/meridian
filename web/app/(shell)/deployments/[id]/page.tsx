import type { Metadata } from "next";
import { DeploymentTitle } from "@/components/record-title";
import { DeploymentView } from "./view";

export const metadata: Metadata = { title: "Deployment · Meridian" };

const DeploymentPage = () => {
  return (
    <>
      <DeploymentTitle />
      <DeploymentView />
    </>
  );
};

export default DeploymentPage;
