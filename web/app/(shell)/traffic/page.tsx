import type { Metadata } from "next";
import { TrafficView } from "./view";

export const metadata: Metadata = { title: "Traffic · Meridian" };

const TrafficPage = () => {
  return <TrafficView />;
};

export default TrafficPage;
