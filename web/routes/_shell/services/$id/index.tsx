import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServiceView } from "@/views/shell/services/id/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="service" />
      <ServiceView />
    </>
  );
};

export const Route = createFileRoute("/_shell/services/$id/")({
  staticData: { title: "Service · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
