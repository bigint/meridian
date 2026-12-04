import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServiceNetworkingView } from "./view";

export const metadata: Metadata = {
  title: "Networking · Service settings · Meridian"
};

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Networking" />
      <ServiceNetworkingView />
    </>
  );
};

export default Page;
