import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceDangerView } from "@/views/shell/services/id/settings/danger/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Danger zone" />
      <ServiceDangerView />
    </>
  );
};

export const Route = createFileRoute("/_shell/services/$id/settings/danger")({
  staticData: { title: "Danger zone · Service settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
