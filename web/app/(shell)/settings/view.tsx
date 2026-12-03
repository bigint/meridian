"use client";

import { useQuery } from "@tanstack/react-query";
import { useCrumbs } from "@/components/crumbs";
import { Pending } from "@/components/pending";
import { AboutCard } from "@/components/settings/about";
import { AppearanceCard } from "@/components/settings/appearance";
import { SettingsPage } from "@/components/settings/layout";
import { ObservabilityCard } from "@/components/settings/observability-card";
import { SessionsCard } from "@/components/settings/sessions";
import { queries } from "@/lib/api/queries";
import { AccountCard, GeneralCard } from "./forms";

// Settings: where Meridian runs, your account and its sessions, where
// history is kept, the theme and the version. Keys for GitHub and
// Cloudflare are under Integrations.
export function SettingsView() {
  useCrumbs([{ label: "Settings", href: "/settings" }]);
  const settings = useQuery(queries.settings());
  const session = useQuery(queries.session());
  if (!settings.data || !session.data) {
    return <Pending queries={[settings, session]} />;
  }

  return (
    <SettingsPage
      page="settings"
      title="Settings"
      meta="This Meridian, your account and where it stores logs."
    >
      <GeneralCard account={settings.data.account} />
      <AccountCard user={settings.data.user} />
      <SessionsCard />
      <ObservabilityCard />
      <AppearanceCard />
      <AboutCard version={session.data.version} />
    </SettingsPage>
  );
}
