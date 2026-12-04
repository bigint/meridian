import type { Metadata } from "next";
import { ServiceMetricsView } from "./view";

export const metadata: Metadata = { title: "Metrics · Service · Meridian" };

const ServiceMetricsPage = () => {
  return <ServiceMetricsView />;
};

export default ServiceMetricsPage;
