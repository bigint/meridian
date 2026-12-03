import type { Metadata } from "next";
import { EventsView } from "./view";

export const metadata: Metadata = { title: "Activity · Meridian" };

const EventsPage = () => {
  return <EventsView />;
};

export default EventsPage;
