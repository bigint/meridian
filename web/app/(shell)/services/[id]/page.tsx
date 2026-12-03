import type { Metadata } from "next";
import { ServiceView } from "./view";

export const metadata: Metadata = { title: "Service · Meridian" };

export default function ServicePage() {
  return <ServiceView />;
}
