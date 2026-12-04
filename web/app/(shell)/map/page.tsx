import type { Metadata } from "next";
import { ServersGate } from "@/components/no-servers";
import { MapView } from "./view";

export const metadata: Metadata = { title: "Map · Meridian" };

const MapPage = () => {
  return (
    <ServersGate title="Map" href="/map">
      <MapView />
    </ServersGate>
  );
};

export default MapPage;
