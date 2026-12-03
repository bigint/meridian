import type { Metadata } from "next";
import { BoardView } from "./board-view";

export const metadata: Metadata = { title: "Overview · Meridian" };

const OverviewPage = () => {
  return <BoardView path="/" />;
};

export default OverviewPage;
