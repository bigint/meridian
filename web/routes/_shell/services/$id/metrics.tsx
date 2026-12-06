import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceMetricsView } from "@/views/shell/services/id/metrics/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Metrics" />
      <ServiceMetricsView />
    </>
  );
};

export const Route = createFileRoute("/_shell/services/$id/metrics")({
  staticData: { title: "Metrics · Service · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
