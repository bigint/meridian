"use client";

import { useQuery } from "@tanstack/react-query";
import { useCrumbs } from "@/components/crumbs";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { queries } from "@/lib/api/queries";
import { GeneralCard } from "../forms";

// Settings · Meridian's location: where Meridian runs, the place the map draws as the hub.
export const HubView = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "Meridian's location", href: "/settings/hub" }
  ]);
  const settings = useQuery(queries.settings());
  return (
    <SettingsTab title="Meridian's location">
      {settings.data ? (
        <GeneralCard location={settings.data.location} />
      ) : (
        <Pending queries={[settings]} />
      )}
    </SettingsTab>
  );
};
