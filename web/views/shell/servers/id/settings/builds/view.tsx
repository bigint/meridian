import { SettingsTab } from "@/components/settings/layout";
import { useServer, useServerCrumbs } from "../../frame";
import { BuildsCard } from "./builds-form";

export const ServerBuildsView = () => {
  const server = useServer();
  useServerCrumbs(
    { label: "Settings", href: `/servers/${server.id}/settings` },
    { label: "Builds" }
  );
  return (
    <SettingsTab title="Builds">
      <BuildsCard id={server.id} concurrency={server.build_concurrency} />
    </SettingsTab>
  );
};
