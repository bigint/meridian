import { SettingsTab } from "@/components/settings/layout";
import { useServer, useServerCrumbs } from "../../frame";
import { BuildsCard } from "./builds-form";

export const ServerBuildsView = () => {
  const server = useServer();
  useServerCrumbs("Builds");
  return (
    <SettingsTab title="Builds">
      <BuildsCard id={server.id} concurrency={server.build_concurrency} />
    </SettingsTab>
  );
};
