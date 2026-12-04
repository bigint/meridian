import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { NewServiceView } from "./view";

export const metadata: Metadata = { title: "Add service · Meridian" };

const NewServicePage = () => {
  return (
    <>
      <RecordTitle kind="project" tab="Add service" />
      <NewServiceView />
    </>
  );
};

export default NewServicePage;
