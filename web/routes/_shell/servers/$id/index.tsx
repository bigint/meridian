import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServerView } from "@/views/shell/servers/id/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="server" />
      <ServerView />
    </>
  );
};

export const Route = createFileRoute("/_shell/servers/$id/")({
  staticData: { title: "Server · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
