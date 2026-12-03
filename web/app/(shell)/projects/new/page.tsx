import type { Metadata } from "next";
import { NewProjectView } from "./view";

export const metadata: Metadata = { title: "New project · Meridian" };

export default function NewProjectPage() {
  return <NewProjectView />;
}
