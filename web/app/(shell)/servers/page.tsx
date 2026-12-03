import type { Metadata } from "next";
import { ServersView } from "./view";

export const metadata: Metadata = { title: "Servers · Meridian" };

const ServersPage = () => {
  return <ServersView />;
};

export default ServersPage;
