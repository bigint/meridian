import type { Metadata } from "next";
import { ServiceNetworkingView } from "./view";

export const metadata: Metadata = {
  title: "Networking · Service settings · Meridian"
};

const Page = () => {
  return <ServiceNetworkingView />;
};

export default Page;
