import type { Metadata } from "next";
import { MapView } from "./view";

export const metadata: Metadata = { title: "Map · Meridian" };

export default function MapPage() {
  return <MapView />;
}
