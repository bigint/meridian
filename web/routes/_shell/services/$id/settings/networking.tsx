import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceNetworkingView } from "@/views/shell/services/id/settings/networking/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" tab="Networking" />
      <ServiceNetworkingView />
    </>
  );
};

export const Route = createFileRoute(
  "/_shell/services/$id/settings/networking"
)({
  staticData: { title: "Networking · Service settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
