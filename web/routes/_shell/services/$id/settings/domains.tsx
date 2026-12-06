import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceDomainsView } from "@/views/shell/services/id/settings/domains/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Domains" />
      <ServiceDomainsView />
    </>
  );
};

export const Route = createFileRoute("/_shell/services/$id/settings/domains")({
  staticData: { title: "Domains · Service settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
