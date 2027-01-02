import { SettingsTab } from "@/components/settings/layout";
import { useServer, useServerCrumbs } from "../../frame";
import { EdgeCard } from "./edge-form";

export const ServerEdgeView = () => {
  const server = useServer();
  useServerCrumbs("Edge");
  return (
    <SettingsTab title="Edge">
      <EdgeCard id={server.id} edge={server.edge} region={server.region} />
    </SettingsTab>
  );
};
