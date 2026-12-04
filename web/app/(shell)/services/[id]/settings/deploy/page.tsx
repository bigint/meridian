import type { Metadata } from "next";
import { ServiceDeployView } from "./view";

export const metadata: Metadata = {
  title: "Deploy · Service settings · Meridian"
};

const Page = () => {
  return <ServiceDeployView />;
};

export default Page;
