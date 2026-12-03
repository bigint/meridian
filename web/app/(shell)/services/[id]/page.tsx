import type { Metadata } from "next";
import { ServiceView } from "./view";

export const metadata: Metadata = { title: "Service · Meridian" };

const ServicePage = () => {
  return <ServiceView />;
};

export default ServicePage;
