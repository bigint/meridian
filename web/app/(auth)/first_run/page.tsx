import type { Metadata } from "next";
import { FirstRun } from "../forms";

export const metadata: Metadata = { title: "Welcome · Meridian" };

export default function FirstRunPage() {
  return <FirstRun />;
}
