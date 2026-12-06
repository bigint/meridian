import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceLogsView } from "@/views/shell/services/id/logs/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Logs" />
      <ServiceLogsView />
    </>
  );
};

export const Route = createFileRoute("/_shell/services/$id/logs")({
  staticData: { title: "Logs · Service · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
