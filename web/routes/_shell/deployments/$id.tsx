import { createFileRoute } from "@tanstack/react-router";
import { DeploymentTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { DeploymentView } from "@/views/shell/deployments/id/view";

const Page = () => {
  return (
    <>
      <DeploymentTitle />
      <DeploymentView />
    </>
  );
};

export const Route = createFileRoute("/_shell/deployments/$id")({
  staticData: { title: "Deployment · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
