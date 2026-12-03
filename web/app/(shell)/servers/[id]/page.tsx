import type { Metadata } from "next";
import { ServerView } from "./view";

export const metadata: Metadata = { title: "Server · Meridian" };

export default function ServerPage() {
  return <ServerView />;
}
