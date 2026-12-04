import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServiceVariablesView } from "./view";

export const metadata: Metadata = { title: "Variables · Service · Meridian" };

const ServiceVariablesPage = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Variables" />
      <ServiceVariablesView />
    </>
  );
};

export default ServiceVariablesPage;
