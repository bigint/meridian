import type { Metadata } from "next";
import { ServiceLogsView } from "./view";

export const metadata: Metadata = { title: "Logs · Service · Meridian" };

const ServiceLogsPage = () => {
  return <ServiceLogsView />;
};

export default ServiceLogsPage;
