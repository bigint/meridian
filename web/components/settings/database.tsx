"use client";

import { useState } from "react";
import { formatValue } from "@/components/charts/format";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Facts } from "@/components/ui/facts";
import { NoValue } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";
import { CardBody, CardFoot, SettingsCard } from "./layout";
import { RetentionDialog } from "./retention";
import { totalOf } from "./storage";

type Postgres = components["schemas"]["PostgresHealth"];
type ClickHouse = components["schemas"]["ClickHouseHealth"];

// Health says whether a database answers.
const Health = ({ ready }: { ready: boolean }) => {
  if (!ready) {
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
      Healthy
    </Badge>
  );
};

// What a fact shows before the database has answered it.
const unknown = <NoValue label="Unknown" />;

// PostgresCard is the Postgres Meridian keeps its records in: whether it
// answers, its version and how big it is.
export const PostgresCard = ({ pg }: { pg: Postgres }) => {
  return (
    <SettingsCard
      id="postgres"
      title={
        <>
          <Icon name="database" className="text-ink-muted" />
          Postgres
          <Health ready={pg.ready} />
        </>
      }
    >
      <CardBody>
        <Facts>
          <dt>Version</dt>
          <dd className="font-mono">{pg.version || unknown}</dd>
          <dt>On disk</dt>
          <dd className="tabular-nums">
            {pg.bytes == null ? unknown : formatValue(pg.bytes, "bytes")}
          </dd>
        </Facts>
      </CardBody>
      {!pg.ready && (
        <CardFoot>
          Postgres isn't answering: Meridian can't read or save records until it
          does.
        </CardFoot>
      )}
    </SettingsCard>
  );
};

// ClickHouseCard is the ClickHouse Meridian keeps history in: whether it
// answers, its version and how big it is, with Retention to change how
// long it keeps data.
export const ClickHouseCard = ({ ch }: { ch: ClickHouse }) => {
  const [editing, setEditing] = useState(false);
  return (
    <SettingsCard
      id="clickhouse"
      title={
        <>
          <Icon name="chart" className="text-ink-muted" />
          ClickHouse
          <Health ready={ch.ready} />
        </>
      }
      end={
        // Into the header's padding, so the header is as tall as Postgres's
        // beside it and their facts line up.
        <Button
          type="button"
          size="small"
          className="-my-1"
          aria-haspopup="dialog"
          onClick={() => setEditing(true)}
        >
          Retention
        </Button>
      }
    >
      <CardBody>
        <Facts>
          <dt>Version</dt>
          <dd className="font-mono">{ch.version || unknown}</dd>
          <dt>On disk</dt>
          <dd className="tabular-nums">
            {ch.ready ? formatValue(totalOf(ch), "bytes") : unknown}
          </dd>
        </Facts>
      </CardBody>
      {!ch.ready && (
        <CardFoot>
          ClickHouse isn't answering, so history is unavailable. Meridian
          retries every 10 seconds.
        </CardFoot>
      )}
      <RetentionDialog
        ch={ch}
        open={editing}
        onClose={() => setEditing(false)}
      />
    </SettingsCard>
  );
};
