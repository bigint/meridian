import type { Metadata } from "next";
import { ServersGate } from "@/components/no-servers";
import { TrafficView } from "./view";

export const metadata: Metadata = { title: "Traffic · Meridian" };

const TrafficPage = () => {
  return (
    <ServersGate title="Traffic" href="/traffic">
      <TrafficView tab="overview" />
    </ServersGate>
  );
};

export default TrafficPage;
