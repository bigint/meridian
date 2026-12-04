import type { Metadata } from "next";
import { ServiceSourceView } from "./view";

export const metadata: Metadata = {
  title: "Source · Service settings · Meridian"
};

const Page = () => {
  return <ServiceSourceView />;
};

export default Page;
