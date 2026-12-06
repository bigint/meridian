import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { MetricsView } from "@/views/shell/projects/id/tabs/metrics/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="project" tab="Metrics" />
      <MetricsView />
    </>
  );
};

export const Route = createFileRoute("/_shell/projects/$id/_tabs/metrics")({
  staticData: { title: "Metrics · Project · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
