"use client";

import { SettingsTab } from "@/components/settings/layout";
import { useServer, useServerCrumbs } from "../../frame";
import { LocationCard } from "./location-form";

// A server's settings · Location: where the map draws it.
export const ServerLocationView = () => {
  const server = useServer();
  useServerCrumbs(
    { label: "Settings", href: `/servers/${server.id}/settings` },
    { label: "Location" }
  );
  return (
    <SettingsTab title="Location">
      <LocationCard
        id={server.id}
        latitude={server.latitude}
        longitude={server.longitude}
      />
    </SettingsTab>
  );
};
