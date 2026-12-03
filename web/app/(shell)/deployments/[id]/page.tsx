import type { Metadata } from "next";
import { DeploymentView } from "./view";

export const metadata: Metadata = { title: "Deployment · Meridian" };

export default function DeploymentPage() {
  return <DeploymentView />;
}
