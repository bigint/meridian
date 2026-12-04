import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServiceSourceView } from "./view";

export const metadata: Metadata = {
  title: "Source · Service settings · Meridian"
};

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Source" />
      <ServiceSourceView />
    </>
  );
};

export default Page;
