"use client";

import { useQuery } from "@tanstack/react-query";
import { useCrumbs } from "@/components/crumbs";
import { Pending } from "@/components/pending";
import { DangerCard } from "@/components/settings/danger";
import { ClickHouseCard, PostgresCard } from "@/components/settings/database";
import { SettingsTab } from "@/components/settings/layout";
import { StorageCard } from "@/components/settings/storage";
import { queries } from "@/lib/api/queries";

// Settings · Database: the Postgres Meridian keeps its records in and the
// ClickHouse it keeps history in. The installer runs both beside Meridian,
// so there is nothing to connect: the page shows their health, what
// ClickHouse stores, how long it keeps it (Retention), and the delete.
export const DatabaseView = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "Database", href: "/settings/database" }
  ]);
  const read = useQuery(queries.database());
  if (!read.data) {
    return (
      <SettingsTab title="Database">
        <Pending queries={[read]} />
      </SettingsTab>
    );
  }
  const { postgres, clickhouse } = read.data;
  return (
    <SettingsTab title="Database">
      <div className="grid grid-cols-[repeat(auto-fit,minmax(300px,1fr))] items-start gap-4">
        <PostgresCard pg={postgres} />
        <ClickHouseCard ch={clickhouse} />
      </div>
      <StorageCard ch={clickhouse} />
      <DangerCard ch={clickhouse} />
    </SettingsTab>
  );
};
