import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServiceLogsView } from "./view";

export const metadata: Metadata = { title: "Logs · Service · Meridian" };

const ServiceLogsPage = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Logs" />
      <ServiceLogsView />
    </>
  );
};

export default ServiceLogsPage;
