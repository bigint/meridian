"use client";

import { useState } from "react";
import { Icon } from "@/components/icon";
import { useEscape } from "@/components/settings/escape";
import { Button } from "@/components/ui/button";
import { cx } from "@/lib/cx";
import {
  attributesOf,
  duration,
  durationTerm,
  groupOf,
  lookOf,
  num,
  type Row,
  stamp,
  text
} from "./model";
import { nameable, type Source } from "./mql";

type Field = {
  name: string;
  shown: string;
  // The value a term takes, for a field the query language filters on.
  value?: string;
  // The two operators its buttons add: = and != , or >= and < for a time.
  ops?: [string, string];
  note?: string;
  tone?: string;
};

const SIGN: Record<string, string> = {
  "=": "=",
  "!=": "≠",
  ">=": "≥",
  "<": "<"
};

// A row's fields, in the order the detail lists them. Only fields MQL can
// filter on carry a value; the rest are shown.
const fieldsOf = (row: Row, source: Source): Field[] => {
  const at = stamp(text(row, "ts"));
  const year = text(row, "ts").slice(0, 4);
  const look = lookOf(groupOf(row, source));
  const eq: [string, string] = ["=", "!="];
  const out: Field[] = [
    {
      name: "ts",
      shown: `${at.day} ${year}, ${at.clock}`,
      note: "set by the range"
    }
  ];
  const plain = (name: string, filter: boolean) => {
    const v = text(row, name);
    if (v === "" && !filter) return;
    out.push({ name, shown: v, ...(filter && v ? { value: v, ops: eq } : {}) });
  };
  if (source === "http") {
    out.push({
      name: "status",
      shown: text(row, "status"),
      value: text(row, "status"),
      ops: eq,
      tone: look.word
    });
    plain("method", true);
    plain("host", true);
    plain("path", true);
    plain("query", false);
    const us = num(row, "duration_us");
    if (us != null)
      out.push({
        name: "duration",
        shown: duration(us),
        value: durationTerm(us),
        ops: [">=", "<"]
      });
  } else {
    out.push({
      name: "level",
      shown: text(row, "level"),
      value: text(row, "level"),
      ops: eq,
      tone: look.text
    });
    if (source === "logs") plain("stream", true);
  }
  const service = text(row, "service");
  const deleted = service.startsWith("deleted service ");
  out.push({
    name: "service",
    shown: service,
    value: deleted ? text(row, "service_id") : service,
    ops: eq
  });
  const deployment = num(row, "deployment");
  if (deployment != null && deployment > 0)
    out.push({
      name: "deployment",
      shown: `#${deployment}`,
      value: String(deployment),
      ops: eq
    });
  if (source !== "build_logs") {
    const replica = text(row, "replica");
    if (replica)
      out.push({
        name: "replica",
        shown: `${text(row, "server")} · ${replica.slice(0, 12)}`,
        value: replica.slice(0, 12),
        ops: eq
      });
    // A server the API can't name reads "server <id>": its term takes the id.
    const server = text(row, "server");
    const unnamed = /^server \d+$/.test(server);
    if (server)
      out.push({
        name: "server",
        shown: server,
        value: unnamed ? String(num(row, "server_id") ?? "") : server,
        ops: eq
      });
  }
  if (source === "http") {
    plain("client_ip", true);
    plain("country", true);
    for (const name of [
      "user_agent",
      "proto",
      "rx_bytes",
      "tx_bytes",
      "cf_ray"
    ])
      plain(name, false);
  } else {
    out.push({ name: "message", shown: text(row, "message"), tone: look.text });
    if (source === "logs")
      for (const [k, v] of Object.entries(attributesOf(row)))
        out.push({
          name: `@${k}`,
          shown: v,
          ...(nameable(k) ? { value: v, ops: eq } : {})
        });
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

const short = (s: string) => (s.length > 40 ? `${s.slice(0, 40)}…` : s);

// A value the query field can carry: one line (the field drops line breaks).
const termable = (value: string | undefined): value is string =>
  value !== undefined && value !== "" && !/[\r\n]/.test(value);

// The picked row: every field, with = and ≠ to add it to the query, and its
// JSON. Nothing until a line is clicked; Close or Escape shuts it. Enter on a
// row moves focus here (DETAIL_ID).
export const RowDetail = ({
  row,
  ...rest
}: {
  row: Row | null;
  source: Source;
  onTerm: (name: string, op: string, value: string) => void;
  onClose: () => void;
}) => {
  return row ? <Detail row={row} {...rest} /> : null;
};

const Detail = ({
  row,
  source,
  onTerm,
  onClose
}: {
  row: Row;
  source: Source;
  onTerm: (name: string, op: string, value: string) => void;
  onClose: () => void;
}) => {
  const [copied, setCopied] = useState<string | null>(null);
  useEscape(onClose);
  const id = String(row.id);
  const json = jsonOf(row);
  const look = lookOf(groupOf(row, source));
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(json);
      setCopied(id);
    } catch {
      setCopied(null);
    }
  };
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
          <Button type="button" size="small" onClick={copy}>
            <Icon name={copied === id ? "copied" : "copy"} size={14} />
            <span aria-live="polite">
              {copied === id ? "Copied" : "Copy JSON"}
            </span>
          </Button>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            data-tooltip="Close (Esc)"
            className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md border-0 bg-transparent text-ink-muted hover:bg-raised hover:text-ink icons:size-4"
          >
            <Icon name="missing" />
          </button>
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
              {termable(f.value) && f.ops ? (
                f.ops.map((op) => {
                  const term = `${f.name}${op}${f.value}`;
                  return (
                    <button
                      key={op}
                      type="button"
                      onClick={() => onTerm(f.name, op, f.value ?? "")}
                      aria-label={`Add ${short(term)} to the query`}
                      title={`Add ${short(term)} to the query`}
                      className="grid size-6 cursor-pointer place-items-center rounded-md border-0 bg-transparent font-mono text-sm text-ink-muted hover:bg-raised hover:text-ink"
                    >
                      {SIGN[op]}
                    </button>
                  );
                })
              ) : f.note ? (
                <span className="pe-2 text-xs text-ink-muted">{f.note}</span>
              ) : null}
            </span>
          </li>
        ))}
      </ul>
      <div className="flex flex-col gap-2 px-4 pt-3 pb-4">
        <span className="text-2xs font-medium tracking-wider text-ink-muted uppercase">
          JSON
        </span>
        <pre className="max-h-75 overflow-auto rounded-lg border border-line bg-surface px-3 py-2.5 text-xs/4.5 whitespace-pre text-ink">
          {json}
        </pre>
      </div>
    </aside>
  );
};
