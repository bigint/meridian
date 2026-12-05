"use client";

import { useQuery } from "@tanstack/react-query";
import { useCrumbs } from "@/components/crumbs";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { queries } from "@/lib/api/queries";
import { GeneralCard } from "../forms";

// Settings · Location: where Meridian runs, the place the map draws as the hub.
export const HubView = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "Location", href: "/settings/hub" }
  ]);
  const settings = useQuery(queries.settings());
  return (
    <SettingsTab title="Location">
      {settings.data ? (
        <GeneralCard location={settings.data.location} />
      ) : (
        <Pending queries={[settings]} />
      )}
    </SettingsTab>
  );
};
