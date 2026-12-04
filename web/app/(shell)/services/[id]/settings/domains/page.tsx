import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServiceDomainsView } from "./view";

export const metadata: Metadata = {
  title: "Domains · Service settings · Meridian"
};

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Domains" />
      <ServiceDomainsView />
    </>
  );
};

export default Page;
