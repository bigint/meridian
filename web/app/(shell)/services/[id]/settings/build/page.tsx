import type { Metadata } from "next";
import { ServiceBuildView } from "./view";

export const metadata: Metadata = {
  title: "Build · Service settings · Meridian"
};

const Page = () => {
  return <ServiceBuildView />;
};

export default Page;
