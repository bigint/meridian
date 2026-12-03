import type { Metadata } from "next";
import { ServersView } from "./view";

export const metadata: Metadata = { title: "Servers · Meridian" };

export default function ServersPage() {
  return <ServersView />;
}
