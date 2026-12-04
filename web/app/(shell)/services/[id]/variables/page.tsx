import type { Metadata } from "next";
import { ServiceVariablesView } from "./view";

export const metadata: Metadata = { title: "Variables · Service · Meridian" };

const ServiceVariablesPage = () => {
  return <ServiceVariablesView />;
};

export default ServiceVariablesPage;
