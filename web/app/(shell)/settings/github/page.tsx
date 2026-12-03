import type { Metadata } from "next";
import { GitHubView } from "./view";

export const metadata: Metadata = { title: "GitHub · Meridian" };

export default function GitHubPage() {
  return <GitHubView />;
}
