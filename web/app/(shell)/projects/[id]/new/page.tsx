import type { Metadata } from "next";
import { NewServiceView } from "./view";

export const metadata: Metadata = { title: "Add service · Meridian" };

export default function NewServicePage() {
  return <NewServiceView />;
}
