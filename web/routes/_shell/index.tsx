import { createFileRoute } from "@tanstack/react-router";
import { ServersGate } from "@/components/no-servers";
import { ShellNotFound } from "@/components/route-states";
import { BoardView } from "@/views/shell/board-view";

const Page = () => {
  return (
    <ServersGate title="Overview" href="/">
      <BoardView path="/" />
    </ServersGate>
  );
};

export const Route = createFileRoute("/_shell/")({
  staticData: { title: "Overview · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
