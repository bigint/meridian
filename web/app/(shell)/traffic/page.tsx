import type { Metadata } from "next";
import { TrafficView } from "./view";

export const metadata: Metadata = { title: "Traffic · Meridian" };

export default function TrafficPage() {
  return <TrafficView />;
}
