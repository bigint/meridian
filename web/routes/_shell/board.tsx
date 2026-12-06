import { createFileRoute } from "@tanstack/react-router";
import { ServersGate } from "@/components/no-servers";
import { ShellNotFound } from "@/components/route-states";
import { BoardView } from "@/views/shell/board-view";

const Page = () => {
  return (
    <ServersGate title="Overview" href="/board">
      <BoardView path="/board" />
    </ServersGate>
  );
};

export const Route = createFileRoute("/_shell/board")({
  staticData: { title: "Overview · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
