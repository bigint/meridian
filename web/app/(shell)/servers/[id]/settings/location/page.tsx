import type { Metadata } from "next";
import { ServerLocationView } from "./view";

export const metadata: Metadata = {
  title: "Location · Server settings · Meridian"
};

const ServerLocationPage = () => {
  return <ServerLocationView />;
};

export default ServerLocationPage;
