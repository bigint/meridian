"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Pending } from "@/components/pending";
import { CollectionCard } from "@/components/settings/collection";
import { ConnectForm, ConnectionCard } from "@/components/settings/connection";
import { DangerCard } from "@/components/settings/danger";
import { SettingsTab } from "@/components/settings/layout";
import { RetentionCard } from "@/components/settings/retention";
import { StorageCard } from "@/components/settings/storage";
import { Reveal } from "@/components/ui/reveal";
import { queries } from "@/lib/api/queries";

// Settings · Observability: the operator's own ClickHouse. Not connected,
// the page is the connect form. Connected, it shows the connection (with
// Change and Disconnect), what is stored, how long it is kept, each
// server's collection, and the delete.
export const ObservabilityView = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "Observability", href: "/settings/observability" }
  ]);
  const read = useQuery(queries.observability());
  // Change is open for one connection: the one it was opened on. A
  // disconnect, a reconnect or a finished change makes a new connected_at,
  // so the form never reopens on its own.
  const [changeFor, setChangeFor] = useState<string | null>(null);
  if (!read.data) {
    return (
      <SettingsTab title="Observability">
        <Pending queries={[read]} />
      </SettingsTab>
    );
  }
  const o = read.data;
  const changing = o.connected && changeFor === (o.connected_at ?? "");

  return (
    <SettingsTab title="Observability">
      {o.connected && (
        <ConnectionCard
          o={o}
          changing={changing}
          onChange={() =>
            setChangeFor(changing ? null : (o.connected_at ?? ""))
          }
        />
      )}
      {/* Change folds the form open under the connection; the gap above it
          grows with it. */}
      <Reveal
        show={!o.connected || changing}
        className={o.connected ? "-mt-4" : undefined}
      >
        <div className={o.connected ? "pt-4" : undefined}>
          <ConnectForm
            key={changing ? "change" : "connect"}
            o={o}
            changing={changing}
            onCancel={() => setChangeFor(null)}
            onDone={() => setChangeFor(null)}
          />
        </div>
      </Reveal>
      {o.connected && (
        <>
          <StorageCard o={o} />
          <RetentionCard o={o} />
          <CollectionCard o={o} />
          <div className="flex items-start gap-2.5 rounded-tile border border-line px-3.5 py-3">
            <Icon name="shield" className="mt-0.5 text-ink-muted" />
            <div className="flex flex-col gap-1">
              <span className="font-medium">Output is stored as printed</span>
              <span className="text-xs text-ink-muted">
                Meridian doesn&apos;t redact anything. If a service logs a token
                or a customer&apos;s details, it is stored, and anyone who can
                open the project can search it.
              </span>
            </div>
          </div>
          <DangerCard o={o} />
        </>
      )}
    </SettingsTab>
  );
};
