"use client";

import { useQuery } from "@tanstack/react-query";
import { useCrumbs } from "@/components/crumbs";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { queries } from "@/lib/api/queries";
import { AccountCard } from "../forms";

// Settings · Account: your name, email address and password.
export const AccountView = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "Account", href: "/settings/account" }
  ]);
  const settings = useQuery(queries.settings());
  return (
    <SettingsTab title="Account">
      {settings.data ? (
        <AccountCard user={settings.data.user} />
      ) : (
        <Pending queries={[settings]} />
      )}
    </SettingsTab>
  );
};
