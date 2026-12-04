import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServiceDeployView } from "./view";

export const metadata: Metadata = {
  title: "Deploy · Service settings · Meridian"
};

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Deploy settings" />
      <ServiceDeployView />
    </>
  );
};

export default Page;
