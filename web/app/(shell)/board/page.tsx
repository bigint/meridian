import type { Metadata } from "next";
import { BoardView } from "../board-view";

export const metadata: Metadata = { title: "Board · Meridian" };

export default function BoardPage() {
  return <BoardView path="/board" />;
}
