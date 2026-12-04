import type { Metadata } from "next";
import { ServiceDomainsView } from "./view";

export const metadata: Metadata = {
  title: "Domains · Service settings · Meridian"
};

const Page = () => {
  return <ServiceDomainsView />;
};

export default Page;
