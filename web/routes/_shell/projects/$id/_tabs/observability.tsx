import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ObservabilityView } from "@/views/shell/projects/id/tabs/observability/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="project" tab="Observability" />
      <ObservabilityView />
    </>
  );
};

export const Route = createFileRoute(
  "/_shell/projects/$id/_tabs/observability"
)({
  staticData: { title: "Observability · Project · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
