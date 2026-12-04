import type { Metadata } from "next";
import { ServersGate } from "@/components/no-servers";
import { BoardView } from "../board-view";

export const metadata: Metadata = { title: "Overview · Meridian" };

const BoardPage = () => {
  return (
    <ServersGate title="Overview" href="/board">
      <BoardView path="/board" />
    </ServersGate>
  );
};

export default BoardPage;
