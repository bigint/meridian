import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceBuildView } from "@/views/shell/services/id/settings/build/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Build settings" />
      <ServiceBuildView />
    </>
  );
};

export const Route = createFileRoute("/_shell/services/$id/settings/build")({
  staticData: { title: "Build · Service settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
