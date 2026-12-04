import type { Metadata } from "next";
import { ServiceDangerView } from "./view";

export const metadata: Metadata = {
  title: "Danger zone · Service settings · Meridian"
};

const Page = () => {
  return <ServiceDangerView />;
};

export default Page;
