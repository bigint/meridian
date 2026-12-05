"use client";

import { Icon } from "@/components/icon";
import { RouteMap } from "@/components/map/route";
import { useEscape } from "@/components/settings/escape";
import { Button } from "@/components/ui/button";
import { IconButton } from "@/components/ui/icon-button";
import { cx } from "@/lib/cx";
import { clockMs, longDate } from "@/lib/time";
import { useCopy } from "@/lib/use-copy";
import { asId, shortId } from "@/lib/uuid";
import type { Filters, Level, Source, Status, Stream } from "./filters";
import {
  attributesOf,
  duration,
  groupOf,
  lookOf,
  num,
  type Row,
  stamp,
  text
} from "./model";

type Field = {
  name: string;
  shown: string;
  // The filters its button sets, for a field the explorer filters on.
  filter?: Partial<Filters>;
  note?: string;
  tone?: string;
};

// A row's fields, in the order the detail lists them. Only fields the
// explorer filters on carry a filter; the rest are shown.
const fieldsOf = (row: Row, source: Source): Field[] => {
  const ts = text(row, "ts");
  const valid = !Number.isNaN(Date.parse(ts));
  const look = lookOf(groupOf(row, source));
  const out: Field[] = [
    {
      name: "ts",
      shown: valid ? `${longDate(ts)}, ${clockMs(ts)} UTC` : ts,
      note: "set by the range"
    }
  ];
  const plain = (name: string) => {
    const v = text(row, name);
    if (v !== "") out.push({ name, shown: v });
  };
  if (source === "http") {
    out.push({
      name: "status",
      shown: text(row, "status"),
      filter: { status: [groupOf(row, source) as Status] },
      tone: look.word
    });
    plain("method");
    plain("host");
    plain("path");
    plain("query");
    const us = num(row, "duration_us");
    if (us != null) out.push({ name: "duration", shown: duration(us) });
  } else {
    const level = text(row, "level");
    out.push({
      name: "level",
      shown: level,
      filter: { levels: [level as Level] },
      tone: look.text
    });
    if (source === "logs") {
      const stream = text(row, "stream");
      if (stream)
        out.push({
          name: "stream",
          shown: stream,
          filter: { stream: stream as Stream }
        });
    }
  }
  const serviceId = asId(text(row, "service_id"));
  out.push({
    name: "service",
    shown: text(row, "service"),
    filter: serviceId ? { service: serviceId } : undefined
  });
  const deployment = asId(text(row, "deployment"));
  if (deployment)
    out.push({
      name: "deployment",
      shown: shortId(deployment),
      filter: { deployment }
    });
  if (source !== "build_logs") {
    const replica = text(row, "replica");
    if (replica)
      out.push({
        name: "replica",
        shown: `${text(row, "server")} · ${replica.slice(0, 12)}`,
        filter: { replica: replica.slice(0, 12) }
      });
    const server = text(row, "server");
    const serverId = asId(text(row, "server_id"));
    if (server)
      out.push({
        name: "server",
        shown: server,
        filter: serverId ? { server: serverId } : undefined
      });
  }
  if (source === "http") {
    for (const name of [
      "client_ip",
      "country",
      "user_agent",
      "proto",
      "rx_bytes",
      "tx_bytes",
      "cf_ray",
      "trace"
    ])
      plain(name);
  } else {
    out.push({ name: "message", shown: text(row, "message"), tone: look.text });
    if (source === "logs")
      for (const [k, v] of Object.entries(attributesOf(row)))
        out.push({ name: `@${k}`, shown: v });
  }
  return out;
};

// What Copy JSON copies: the row as the API answered it, without the ids
// that only join it to other tables.
const jsonOf = (row: Row): string => {
  const { id: _id, service_id: _s, server_id: _v, ...rest } = row;
  return JSON.stringify(rest, null, 2);
};

export const DETAIL_ID = "row-detail";

// The picked row: every field, with a button to filter by the ones the
// explorer filters on, and its JSON. Nothing until a line is clicked; Close or Escape shuts it. Enter on a
// row moves focus here (DETAIL_ID).
export const RowDetail = ({
  row,
  ...rest
}: {
  row: Row | null;
  source: Source;
  onFilter: (patch: Partial<Filters>) => void;
  onClose: () => void;
}) => {
  // Keyed by the row, so a copy of one row's JSON doesn't read as another's.
  return row ? <Detail key={String(row.id)} row={row} {...rest} /> : null;
};

const Detail = ({
  row,
  source,
  onFilter,
  onClose
}: {
  row: Row;
  source: Source;
  onFilter: (patch: Partial<Filters>) => void;
  onClose: () => void;
}) => {
  const { copied, copy } = useCopy();
  useEscape(onClose);
  const json = jsonOf(row);
  const look = lookOf(groupOf(row, source));
  return (
    <aside
      id={DETAIL_ID}
      tabIndex={-1}
      className="flex max-h-250 min-w-0 flex-[1_1_320px] flex-col overflow-auto border-line outline-none focus-visible:ring-2 focus-visible:ring-accent/40 lg:border-l"
      aria-labelledby="detail-h"
    >
      <div className="flex items-center justify-between gap-2 border-b border-line ps-4 pe-2.5 py-2.5">
        <span className="inline-flex min-w-0 items-center gap-2">
          <span
            className={cx("size-2 shrink-0 rounded-full", look.dot)}
            aria-hidden="true"
          />
          <h3 id="detail-h" className="text-sm font-semibold">
            Row detail
          </h3>
          <span className="font-mono text-xs text-ink-muted">
            {stamp(text(row, "ts")).clock}
          </span>
        </span>
        <span className="inline-flex shrink-0 items-center gap-1">
          <Button type="button" size="small" onClick={() => copy(json)}>
            <Icon name={copied ? "copied" : "copy"} size={14} />
            {copied ? "Copied" : "Copy JSON"}
          </Button>
          <span role="status" className="sr-only">
            {copied ? "Copied" : ""}
          </span>
          <IconButton
            icon="close"
            label="Close"
            aria-keyshortcuts="Escape"
            onClick={onClose}
          />
        </span>
      </div>
      <ul aria-label="Fields">
        {fieldsOf(row, source).map((f) => (
          <li
            key={f.name}
            className="grid min-h-8.5 grid-cols-[100px_1fr_auto] items-center gap-2 border-b border-line py-1 ps-4 pe-2"
          >
            <span
              className={cx(
                "font-mono text-xs break-all",
                f.name.startsWith("@") ? "text-chart-2" : "text-ink-muted"
              )}
            >
              {f.name}
            </span>
            <span
              className={cx(
                "min-w-0 font-mono text-xs [overflow-wrap:anywhere]",
                f.tone ?? "text-ink"
              )}
            >
              {f.shown}
            </span>
            <span className="inline-flex gap-0.5">
              {f.filter ? (
                <IconButton
                  icon="filter"
                  label={`Only ${f.name} ${f.shown}`}
                  onClick={() => f.filter && onFilter(f.filter)}
                />
              ) : f.note ? (
                <span className="pe-2 text-xs text-ink-muted">{f.note}</span>
              ) : null}
            </span>
          </li>
        ))}
      </ul>
      {source === "http" && (
        <RouteMap
          trace={text(row, "trace")}
          cfRay={text(row, "cf_ray")}
          servedBy={text(row, "server_id")}
        />
      )}
      <div className="flex flex-col gap-2 px-4 pt-3 pb-4">
        <span className="text-xs font-medium text-ink-muted">JSON</span>
        <pre className="max-h-75 overflow-auto rounded-card border border-line bg-surface px-3 py-2.5 text-xs/4.5 whitespace-pre text-ink">
          {json}
        </pre>
      </div>
    </aside>
  );
};
