"use client";

import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import type { components } from "@/lib/api/schema";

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
