import type { Metadata } from "next";
import { MapView } from "./view";

export const metadata: Metadata = { title: "Map · Meridian" };

const MapPage = () => {
  return <MapView />;
};

export default MapPage;
