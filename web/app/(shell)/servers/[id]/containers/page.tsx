import type { Metadata } from "next";
import { ServerContainersView } from "./view";

export const metadata: Metadata = { title: "Containers · Server · Meridian" };

const ServerContainersPage = () => {
  return <ServerContainersView />;
};

export default ServerContainersPage;
