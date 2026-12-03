"use client";

import { useQuery } from "@tanstack/react-query";
import { PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { queries } from "@/lib/api/queries";
import { AccountForm, UserForm } from "./forms";

// Settings: where Meridian runs and your account. Keys for GitHub and
// Cloudflare are under Integrations.
export function SettingsView() {
  const read = useQuery(queries.settings());
  if (!read.data) return <Pending queries={[read]} />;
  const settings = read.data;

  return (
    <>
      <PageHeader title="Settings" />
      <div className="grid gap-6 lg:grid-cols-2">
        <AccountForm account={settings.account} />
        <UserForm user={settings.user} />
      </div>
    </>
  );
}
