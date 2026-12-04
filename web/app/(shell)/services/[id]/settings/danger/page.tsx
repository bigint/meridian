import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServiceDangerView } from "./view";

export const metadata: Metadata = {
  title: "Danger zone · Service settings · Meridian"
};

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Danger zone" />
      <ServiceDangerView />
    </>
  );
};

export default Page;
