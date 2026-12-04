import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServiceBuildView } from "./view";

export const metadata: Metadata = {
  title: "Build · Service settings · Meridian"
};

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Build settings" />
      <ServiceBuildView />
    </>
  );
};

export default Page;
