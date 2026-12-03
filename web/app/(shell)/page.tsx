import type { Metadata } from "next";
import { BoardView } from "./board-view";

export const metadata: Metadata = { title: "Overview · Meridian" };

export default function OverviewPage() {
  return <BoardView path="/" />;
}
