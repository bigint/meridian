import type { Metadata } from "next";
import { ServersGate } from "@/components/no-servers";
import { BoardView } from "./board-view";

export const metadata: Metadata = { title: "Overview · Meridian" };

const OverviewPage = () => {
  return (
    <ServersGate title="Overview" href="/">
      <BoardView path="/" />
    </ServersGate>
  );
};

export default OverviewPage;
