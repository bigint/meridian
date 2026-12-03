import type { Metadata } from "next";
import { BoardView } from "../board-view";

export const metadata: Metadata = { title: "Board · Meridian" };

const BoardPage = () => {
  return <BoardView path="/board" />;
};

export default BoardPage;
