"use client";

import { useQuery } from "@tanstack/react-query";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { Facts } from "@/components/ui/facts";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { CardBody, CardFoot, SettingsCard } from "./layout";

type Observability = components["schemas"]["Observability"];

// ConnectionBadge says how history stands: off, connected, or connected
// but not answering.
export function ConnectionBadge({
  o,
  long = false
}: {
  o: Observability;
  long?: boolean;
}) {
  if (!o.connected) {
    return (
      <Badge>
        <Icon name="off" />
        Not connected
      </Badge>
    );
  }
  if (!o.ready) {
    return (
      <Badge tone="warn">
        <Icon name="warn" />
        Not answering
      </Badge>
    );
  }
  return (
    <Badge tone="ok">
      <Icon name="check" />
      {long ? "Connected to ClickHouse" : "Connected"}
    </Badge>
  );
}

// ObservabilityCard sums up Settings · Observability on /settings: where
// history is kept and for how long, and the way there.
export function ObservabilityCard() {
  const read = useQuery(queries.observability());
  const o = read.data;
  return (
    <SettingsCard
      id="observability"
      title="Observability"
      end={o && <ConnectionBadge o={o} long />}
    >
      <CardBody>
        {o ? (
          <Facts>
            <dt>ClickHouse</dt>
            <dd className={o.connected ? "font-mono" : undefined}>
              {o.connected ? (
                `${o.url} · ${o.database}`
              ) : (
                <span className="text-ink-muted">
                  Not connected. History is off: live logs, stats and traffic
                  work as they do.
                </span>
              )}
            </dd>
            {o.connected && (
              <>
                <dt>Stores</dt>
                <dd>Metrics, runtime logs, build logs and HTTP requests</dd>
              </>
            )}
            <dt>Retention</dt>
            <dd>
              {o.event_days} d events / {o.metrics_days} d metrics
            </dd>
          </Facts>
        ) : (
          <Pending queries={[read]} />
        )}
      </CardBody>
      <CardFoot>
        <ButtonLink href="/settings/observability" size="small">
          {o && !o.connected ? "Connect" : "Manage"}
        </ButtonLink>
        <span>Logins, retention and which servers are shipping logs.</span>
      </CardFoot>
    </SettingsCard>
  );
}
