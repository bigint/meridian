import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceDeployView } from "@/views/shell/services/id/settings/deploy/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Deploy settings" />
      <ServiceDeployView />
    </>
  );
};

export const Route = createFileRoute("/_shell/services/$id/settings/deploy")({
  staticData: { title: "Deploy · Service settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
