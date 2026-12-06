import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceSourceView } from "@/views/shell/services/id/settings/source/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Source" />
      <ServiceSourceView />
    </>
  );
};

export const Route = createFileRoute("/_shell/services/$id/settings/source")({
  staticData: { title: "Source · Service settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
