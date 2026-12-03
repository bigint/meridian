import type { Metadata } from "next";
import { ServiceLogsView } from "./view";

export const metadata: Metadata = { title: "Logs · Meridian" };

export default function ServiceLogsPage() {
  return <ServiceLogsView />;
}
