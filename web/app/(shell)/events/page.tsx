import type { Metadata } from "next";
import { EventsView } from "./view";

export const metadata: Metadata = { title: "Activity · Meridian" };

export default function EventsPage() {
  return <EventsView />;
}
