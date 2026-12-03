import type { Metadata } from "next";
import { ProjectView } from "./view";

export const metadata: Metadata = { title: "Project · Meridian" };

export default function ProjectPage() {
  return <ProjectView />;
}
