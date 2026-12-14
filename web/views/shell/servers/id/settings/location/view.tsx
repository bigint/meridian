import { SettingsTab } from "@/components/settings/layout";
import { useServer, useServerCrumbs } from "../../frame";
import { LocationCard } from "./location-form";

export const ServerLocationView = () => {
  const server = useServer();
  useServerCrumbs("Location");
  return (
    <SettingsTab title="Location">
      <LocationCard
        id={server.id}
        latitude={server.latitude}
        longitude={server.longitude}
        region={server.region}
      />
    </SettingsTab>
  );
};
