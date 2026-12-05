import type { Metadata } from "next";
import { ServersGate } from "@/components/no-servers";
import { TrafficView } from "../view";

export const metadata: Metadata = { title: "Live · Traffic · Meridian" };

const TrafficLivePage = () => {
  return (
    <ServersGate title="Traffic" href="/traffic">
      <TrafficView tab="live" />
    </ServersGate>
  );
};

export default TrafficLivePage;
