import type { Metadata } from "next";
import { PlacementLogsView } from "./view";

export const metadata: Metadata = { title: "Logs · Meridian" };

export default function PlacementLogsPage() {
  return <PlacementLogsView />;
}
