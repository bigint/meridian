import type { Metadata } from "next";
import { NewProjectView } from "./view";

export const metadata: Metadata = { title: "New project · Meridian" };

const NewProjectPage = () => {
  return <NewProjectView />;
};

export default NewProjectPage;
