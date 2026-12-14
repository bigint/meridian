import { SettingsTab } from "@/components/settings/layout";
import { useServer, useServerCrumbs } from "../../frame";
import { EdgeCard } from "./edge-form";

export const ServerEdgeView = () => {
  const server = useServer();
  useServerCrumbs("Edge");
  return (
    <SettingsTab title="Edge">
      <EdgeCard
        id={server.id}
        edge={server.edge}
        region={server.region}
        publicIPv4={server.public_ipv4}
        publicIPv6={server.public_ipv6}
        nameserver={server.nameserver}
      />
    </SettingsTab>
  );
};
