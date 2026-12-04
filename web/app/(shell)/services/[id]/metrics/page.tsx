import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServiceMetricsView } from "./view";

export const metadata: Metadata = { title: "Metrics · Service · Meridian" };

const ServiceMetricsPage = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Metrics" />
      <ServiceMetricsView />
    </>
  );
};

export default ServiceMetricsPage;
