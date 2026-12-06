import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceVariablesView } from "@/views/shell/services/id/variables/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Variables" />
      <ServiceVariablesView />
    </>
  );
};

export const Route = createFileRoute("/_shell/services/$id/variables")({
  staticData: { title: "Variables · Service · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
