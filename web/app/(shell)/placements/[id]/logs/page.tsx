import type { Metadata } from "next";
import { PlacementLogsView } from "./view";

export const metadata: Metadata = { title: "Logs · Meridian" };

const PlacementLogsPage = () => {
  return <PlacementLogsView />;
};

export default PlacementLogsPage;
