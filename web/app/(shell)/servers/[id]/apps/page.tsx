import type { Metadata } from "next";
import { ServerAppsView } from "./view";

export const metadata: Metadata = { title: "Apps · Server · Meridian" };

const ServerAppsPage = () => {
  return <ServerAppsView />;
};

export default ServerAppsPage;
