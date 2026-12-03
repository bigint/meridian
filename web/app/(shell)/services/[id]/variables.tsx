"use client";

import Link from "next/link";
import { useState } from "react";
import { ConfirmButton } from "@/components/confirm-button";
import { Icon } from "@/components/icon";
import { AlertBox, Badge, TimeAgo } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Facts } from "@/components/ui/facts";
import { Hint } from "@/components/ui/field";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { Table } from "@/components/ui/table";
import { problemsOf, useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { staged } from "@/lib/staged";
import { saveVariables } from "../changes";

type Service = components["schemas"]["ServiceDetail"];
// tall marks a row whose value has had a line break: it keeps its
// textarea while edited, even when the breaks are taken out.
type Row = { key: number; name: string; value: string; tall?: boolean };
type Mode = "table" | "raw";

const MASK = "••••••••";

// A value as it is written in the .env text. A plain value is written as
// it is. One with a line break, a quote at the start, spaces at either end
// or a " #" that would read as a comment is put in double quotes, with \\,
// \" and line breaks escaped, so the text reads back to the same value and
// keeps one variable a line.
const envValue = (value: string): string => {
  if (
    !/[\n\r]/.test(value) &&
    value === value.trim() &&
    !/^["']/.test(value) &&
    !/\s#/.test(value)
  ) {
    return value;
  }
  const escaped = value
    .replace(/\\/g, "\\\\")
    .replace(/"/g, '\\"')
    .replace(/\n/g, "\\n")
    .replace(/\r/g, "\\r");
  return `"${escaped}"`;
};

// The rows as a .env file: one NAME=value a line.
const toEnv = (rows: Row[]): string => {
  return rows
    .filter((r) => r.name.trim() !== "")
    .map((r) => `${r.name}=${envValue(r.value)}`)
    .join("\n");
};

// What a double-quoted value means: \n, \r and \t are line breaks and a
// tab, \\ and \" a backslash and a quote; any other backslash stays.
const unquoted = (text: string): string => {
  return text.replace(/\\([nrt"\\])/g, (_, c: string) =>
    c === "n" ? "\n" : c === "r" ? "\r" : c === "t" ? "\t" : c
  );
};

// Where the quote that opens text closes: the index of the closing quote
// in text (which starts just after the opening one), or -1.
const closing = (text: string, quote: string): number => {
  for (let i = 0; i < text.length; i++) {
    if (quote === '"' && text[i] === "\\") i++;
    else if (text[i] === quote) return i;
  }
  return -1;
};

type Parsed = {
  rows: Row[];
  // Lines with no =, by number.
  bare: number[];
  // Other problems, in words.
  problems: string[];
};

// A .env file as rows: one NAME=value a line. Blank lines and lines
// starting with # are ignored, and so is a # after a space in a value that
// isn't quoted, as most .env readers do. A value in double quotes reads \n,
// \" and \\ escapes; one in single quotes is taken as it is. Either may run
// over several lines until its closing quote, so a pasted key reads as one
// value. Windows line ends read as plain ones. A line with no = is not a
// variable: it is refused rather than set an empty one.
const fromEnv = (text: string): Parsed => {
  const lines = text.split(/\r?\n/);
  const out: Parsed = { rows: [], bare: [], problems: [] };
  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i] ?? "";
    const line = raw.trim();
    if (line === "" || line.startsWith("#")) continue;
    const at = raw.indexOf("=");
    if (at < 0) {
      out.bare.push(i + 1);
      continue;
    }
    const name = raw
      .slice(0, at)
      .replace(/^\s*export\s+/, "")
      .trim();
    let value = raw.slice(at + 1).trim();
    const quote = value[0];
    if (quote === '"' || quote === "'") {
      const first = i;
      let body = raw
        .slice(at + 1)
        .trimStart()
        .slice(1);
      let end = closing(body, quote);
      while (end < 0 && i + 1 < lines.length) {
        i++;
        body += `\n${lines[i] ?? ""}`;
        end = closing(body, quote);
      }
      if (end < 0) {
        out.problems.push(
          `The quote that opens ${name || "a value"} on line ${first + 1} is never closed.`
        );
        break;
      }
      const rest = body.slice(end + 1).trim();
      if (rest !== "" && !rest.startsWith("#")) {
        out.problems.push(
          `Line ${i + 1} has text after the closing quote of ${name || "a value"}.`
        );
        continue;
      }
      value = body.slice(0, end);
      if (quote === '"') value = unquoted(value);
    } else {
      value = value.replace(/\s#.*$/, "");
    }
    out.rows.push({ key: out.rows.length, name, value });
  }
  return out;
};

// What is wrong with the raw text, said in words. Lines with no = are
// named by number only: a stray line may be a value pasted on its own.
const problemsIn = ({ bare, problems }: Parsed): string[] => {
  const said = [...problems];
  if (bare.length > 0) {
    const list =
      bare.length > 6
        ? `${bare.slice(0, 6).join(", ")} and ${bare.length - 6} more`
        : bare.join(", ");
    said.unshift(
      `${bare.length === 1 ? "Line" : "Lines"} ${list} ${bare.length === 1 ? "has" : "have"} no =.`
    );
  }
  return said;
};

// What a save sends: the rows as name and value fields.
const formOf = (rows: Row[]): FormData => {
  const form = new FormData();
  for (const r of rows) {
    form.append("name", r.name);
    form.append("value", r.value);
  }
  return form;
};

// The steps a value takes, and where this service's stand.
const HowTheyReach = ({
  service,
  changed
}: {
  service: Service;
  changed: boolean;
}) => {
  const steps = [
    <>
      Saved encrypted in Meridian&apos;s database with{" "}
      <span className="font-mono">MERIDIAN_SECRETS_KEY</span>. Nobody reads them
      back without signing in.
    </>,
    <>A save stages them. The running container keeps its old values.</>,
    <>
      The next deploy hands them to the container as its environment, on every
      server it runs on.
    </>
  ];
  return (
    <section
      className="rounded-tile border border-line bg-canvas"
      aria-labelledby="variables-how"
    >
      <div className="border-b border-line px-4 py-3 font-medium">
        <h2 id="variables-how">How variables reach the service</h2>
      </div>
      <div className="flex flex-col gap-3.5 p-4">
        {steps.map((step, i) => (
          <div
            // biome-ignore lint/suspicious/noArrayIndexKey: the steps are fixed
            key={i}
            className="flex gap-2.5"
          >
            <span className="inline-grid size-8 shrink-0 place-items-center rounded-full bg-raised text-xs font-semibold text-ink-muted">
              {i + 1}
            </span>
            <p className="text-xs">{step}</p>
          </div>
        ))}
        <Facts className="text-xs">
          <dt>Key</dt>
          <dd>
            <Badge tone="ok">✓ Set</Badge>
          </dd>
          <dt>Staged</dt>
          <dd>
            {changed ? "Changed since the last deploy" : "Nothing staged"}
          </dd>
          <dt>Last applied</dt>
          <dd>
            {service.active ? (
              <>
                <Link
                  href={`/deployments/${service.active.id}`}
                  className="text-accent hover:underline"
                >
                  #{service.active.id}
                </Link>
                ,{" "}
                <TimeAgo
                  time={service.active.finished_at ?? service.active.created_at}
                />
              </>
            ) : (
              "Not deployed yet"
            )}
          </dd>
        </Facts>
      </div>
      {changed && (
        <div className="border-t border-line px-4 py-2.5 text-xs text-ink-muted">
          <Link
            href={`/services/${service.id}`}
            className="text-accent hover:underline"
          >
            Deploy the staged change
          </Link>{" "}
          from the Deployments tab.
        </div>
      )}
    </section>
  );
};

// The Variables tab: an editable table (or the raw .env), values hidden
// until shown. Saving stages them; they deploy with the next Deploy.
export const Variables = ({
  service,
  vars
}: {
  service: Service;
  vars: Record<string, string>;
}) => {
  const save = useAction({
    run: (form: FormData) => saveVariables(service.id, form),
    done: () => ({
      notice: "Variables saved. Deploy the changes to apply them."
    })
  });
  const state = problemsOf(save.error);
  const [showAll, setShowAll] = useState(false);
  const [shown, setShown] = useState<Set<number>>(() => new Set());
  const [mode, setMode] = useState<Mode>("table");
  const [raw, setRaw] = useState("");
  // The rows as they were when the raw editor opened, or as the last save
  // from it sent them: Cancel goes back to them.
  const [before, setBefore] = useState<Row[] | null>(null);
  const [query, setQuery] = useState("");
  // What is wrong with the raw text, said in words.
  const [rawErrors, setRawErrors] = useState<string[]>([]);
  const [rows, setRows] = useState<Row[]>(() => {
    const list = Object.entries(vars)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([name, value], key) => ({ key, name, value }));
    return list.length > 0 ? list : [{ key: 0, name: "", value: "" }];
  });
  const nextKey = () => Math.max(-1, ...rows.map((r) => r.key)) + 1;
  const update = (key: number, change: Partial<Row>) =>
    setRows(
      rows.map((r) =>
        r.key === key
          ? {
              ...r,
              ...change,
              tall: r.tall || r.value.includes("\n") || undefined
            }
          : r
      )
    );
  const changed =
    service.pending_changes > staged(service.settings, service.draft).length;
  const count = rows.filter((r) => r.name.trim() !== "").length;
  const needle = query.trim().toLowerCase();

  // takeRaw reads the raw text back into rows. Keys are renumbered, so the
  // rows shown one by one are forgotten. It refuses text with a line that
  // is not NAME=value, and says which.
  const takeRaw = (): Row[] | null => {
    const parsed = fromEnv(raw);
    const wrong = problemsIn(parsed);
    if (wrong.length > 0) {
      setRawErrors(wrong);
      return null;
    }
    setRawErrors([]);
    setShown(new Set());
    setRows(
      parsed.rows.length > 0 ? parsed.rows : [{ key: 0, name: "", value: "" }]
    );
    return parsed.rows;
  };
  const pickMode = (next: Mode) => {
    if (next === mode) return;
    if (next === "raw") {
      setRaw(toEnv(rows));
      setBefore(rows);
    } else if (showAll && takeRaw() == null) return;
    setMode(next);
  };
  // Whether the raw editor holds anything Cancel would throw away.
  const dirty =
    mode === "raw" &&
    before != null &&
    (showAll ? raw : toEnv(rows)) !== toEnv(before);
  // Cancel leaves the raw editor for the table as it was before it opened.
  const cancelRaw = () => {
    if (before) setRows(before);
    setShown(new Set());
    setRawErrors([]);
    setBefore(null);
    setMode("table");
  };
  const submit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    // The raw text is only editable with the values shown; hidden, it is a
    // view of the rows.
    const list = mode === "raw" && showAll ? takeRaw() : rows;
    if (list == null) return;
    // Once saved, the raw editor's starting point is what was saved, so
    // Cancel no longer puts back the values from before the save.
    save.mutate(formOf(list), {
      onSuccess: () => setBefore((was) => (was == null ? was : list))
    });
  };

  return (
    <div className="flex flex-wrap items-start gap-6">
      <form
        onSubmit={submit}
        className="flex min-w-0 flex-[999_1_600px] flex-col gap-3"
      >
        <div className="flex flex-wrap items-center gap-2">
          <div
            className={cx(
              "relative max-w-80 flex-[1_1_220px]",
              mode === "raw" && "hidden"
            )}
          >
            <label htmlFor="var-search" className="sr-only">
              Search variables
            </label>
            <Icon
              name="search"
              className="pointer-events-none absolute top-2 left-2.5 text-ink-muted"
            />
            <input
              id="var-search"
              type="search"
              placeholder="Filter by name"
              autoComplete="off"
              className="ps-8"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </div>
          <Button
            type="button"
            size="small"
            pressed={showAll}
            onClick={() => {
              if (mode === "raw") {
                // Hiding again keeps what was typed.
                if (showAll) {
                  if (takeRaw() == null) return;
                } else setRaw(toEnv(rows));
              }
              setShowAll(!showAll);
            }}
          >
            Show values
          </Button>
          <Segmented role="group" aria-label="Editor">
            {(
              [
                ["table", "Table"],
                ["raw", "Raw .env"]
              ] as const
            ).map(([value, label]) => (
              <button
                key={value}
                type="button"
                aria-pressed={mode === value}
                onClick={() => pickMode(value)}
                className={segmentClass()}
              >
                {label}
              </button>
            ))}
          </Segmented>
          <span className="ms-auto inline-flex gap-2">
            {mode === "table" && (
              <Button
                type="button"
                onClick={() =>
                  setRows([...rows, { key: nextKey(), name: "", value: "" }])
                }
              >
                <Icon name="plus" />
                Add variable
              </Button>
            )}
            {mode === "raw" &&
              (dirty ? (
                <ConfirmButton
                  message="Drop the changes made in the raw .env and go back to the table?"
                  onConfirm={cancelRaw}
                >
                  Cancel
                </ConfirmButton>
              ) : (
                <Button type="button" onClick={cancelRaw}>
                  Cancel
                </Button>
              ))}
            <Button type="submit" variant="primary" disabled={save.isPending}>
              Save variables
            </Button>
          </span>
        </div>

        {state.error && (
          <AlertBox tone="bad">
            <p>{state.error}</p>
          </AlertBox>
        )}
        {rawErrors.length > 0 && (
          <AlertBox tone="bad" title="Meridian didn't read the variables">
            <ul>
              {rawErrors.map((message) => (
                <li key={message}>{message}</li>
              ))}
            </ul>
            <p className="flex flex-wrap items-center gap-2">
              Write each variable as NAME=value, or go back to the table as it
              was before these edits.
              <Button type="button" size="small" onClick={cancelRaw}>
                Back to the table
              </Button>
            </p>
          </AlertBox>
        )}
        {state.errors?.vars && (
          <AlertBox tone="bad" title="Meridian didn't save the variables">
            <ul>
              {state.errors.vars.map((message) => (
                <li key={message}>{message}</li>
              ))}
            </ul>
          </AlertBox>
        )}

        {mode === "table" ? (
          <div className="rounded-tile border border-line bg-canvas">
            <div className="relative overflow-x-auto">
              <Table className="w-full">
                <thead>
                  <tr>
                    <th scope="col">Name</th>
                    <th scope="col" className="w-full">
                      Value
                    </th>
                    <th scope="col" className="text-end">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((row, i) => {
                    const open = showAll || shown.has(row.key);
                    const label = row.name || `variable ${i + 1}`;
                    const hidden =
                      needle !== "" && !row.name.toLowerCase().includes(needle);
                    return (
                      <tr key={row.key} className={cx(hidden && "hidden")}>
                        <td>
                          <label
                            htmlFor={`name-${row.key}`}
                            className="sr-only"
                          >
                            Name {i + 1}
                          </label>
                          <input
                            type="text"
                            id={`name-${row.key}`}
                            className="min-w-48 font-mono font-semibold"
                            placeholder="NAME"
                            autoComplete="off"
                            spellCheck={false}
                            value={row.name}
                            onChange={(e) =>
                              update(row.key, { name: e.target.value })
                            }
                          />
                        </td>
                        <td>
                          <div className="flex items-center gap-1.5">
                            <Button
                              type="button"
                              variant="plain"
                              size="small"
                              aria-label={`${open ? "Hide" : "Show"} ${label}`}
                              pressed={open}
                              disabled={showAll}
                              onClick={() => {
                                const next = new Set(shown);
                                if (next.has(row.key)) next.delete(row.key);
                                else next.add(row.key);
                                setShown(next);
                              }}
                            >
                              {open ? "Hide" : "Show"}
                            </Button>
                            <label
                              htmlFor={`value-${row.key}`}
                              className="sr-only"
                            >
                              Value of {label}
                            </label>
                            {!(row.tall || row.value.includes("\n")) ? (
                              <input
                                type={open ? "text" : "password"}
                                id={`value-${row.key}`}
                                className="max-w-none min-w-0 flex-1 font-mono"
                                autoComplete="off"
                                spellCheck={false}
                                value={row.value}
                                onChange={(e) =>
                                  update(row.key, { value: e.target.value })
                                }
                              />
                            ) : open ? (
                              // An input would drop the line breaks; a
                              // textarea keeps them. As many rows as the
                              // value has lines, up to 8, then it scrolls.
                              <textarea
                                id={`value-${row.key}`}
                                className="max-h-48 max-w-none min-w-0 flex-1 resize-y font-mono"
                                rows={Math.min(8, row.value.split("\n").length)}
                                autoComplete="off"
                                spellCheck={false}
                                value={row.value}
                                onChange={(e) =>
                                  update(row.key, { value: e.target.value })
                                }
                              />
                            ) : (
                              // Hidden, it is masked as the others are, and
                              // read-only: typing into a one-line field
                              // would drop its line breaks. Show it to edit.
                              <input
                                type="password"
                                id={`value-${row.key}`}
                                className="max-w-none min-w-0 flex-1 font-mono"
                                title="This value has several lines. Show it to edit it."
                                readOnly
                                value={row.value}
                              />
                            )}
                          </div>
                        </td>
                        <td className="text-end">
                          <Button
                            type="button"
                            variant="plain-danger"
                            size="small"
                            aria-label={`Remove ${label}`}
                            onClick={() =>
                              setRows(rows.filter((r) => r.key !== row.key))
                            }
                          >
                            Remove
                          </Button>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </Table>
            </div>
            <div className="flex flex-col gap-1 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
              <span>
                {count} {count === 1 ? "variable" : "variables"}
                {changed && " · changed since the last deploy"}
              </span>
              <span>
                Meridian also sets <span className="font-mono">PORT</span>,{" "}
                <span className="font-mono">MERIDIAN_SERVICE_NAME</span>,{" "}
                <span className="font-mono">MERIDIAN_PROJECT_NAME</span> and,
                with a domain,{" "}
                <span className="font-mono">MERIDIAN_PUBLIC_DOMAIN</span>.
              </span>
            </div>
          </div>
        ) : (
          <div className="rounded-tile border border-line bg-canvas">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3 font-medium">
              <label htmlFor="raw-env">Raw .env</label>
              <span className="text-xs font-normal text-ink-muted">
                One <span className="font-mono">NAME=value</span> a line. Lines
                starting with #, and a # after a space in an unquoted value, are
                ignored.
              </span>
            </div>
            <div className="flex flex-col gap-2 p-4">
              <textarea
                id="raw-env"
                className="h-105 max-w-none resize-y font-mono"
                spellCheck={false}
                readOnly={!showAll}
                value={
                  showAll
                    ? raw
                    : rows
                        .filter((r) => r.name.trim() !== "")
                        .map((r) => `${r.name}=${MASK}`)
                        .join("\n")
                }
                onChange={(e) => {
                  setRaw(e.target.value);
                  setRawErrors([]);
                }}
              />
              <Hint>
                A value in double quotes reads \n, \&quot; and \\ escapes and
                may run over several lines; one in single quotes is taken as it
                is. Saving replaces every variable with what is here. Values
                stay hidden, and the text can&apos;t be edited, until you turn
                on Show values.
              </Hint>
            </div>
          </div>
        )}
      </form>

      <aside
        className="flex min-w-0 flex-[1_1_280px] flex-col gap-4"
        aria-label="About variables"
      >
        <HowTheyReach service={service} changed={changed} />
      </aside>
    </div>
  );
};

// What the Variables tab shows without MERIDIAN_SECRETS_KEY: values can't
// be kept, so there is nothing to edit.
export const VariablesNeedKey = () => {
  return (
    <div
      className="flex gap-2.5 rounded-tile border border-bad-line bg-bad-soft px-3.5 py-3"
      role="alert"
    >
      <Icon name="warn" className="mt-0.5 text-bad" />
      <div className="flex min-w-0 flex-col gap-1.5">
        <span className="font-medium">Variables can&apos;t be saved</span>
        <span className="text-xs">
          <span className="font-mono">MERIDIAN_SECRETS_KEY</span> isn&apos;t
          set, so Meridian can&apos;t encrypt values. Set it in Meridian&apos;s
          environment and restart Meridian:
        </span>
        <code className="block rounded-lg border border-line bg-surface px-3 py-2.5 font-mono text-xs">
          openssl rand -base64 32
        </code>
        <span className="text-xs text-ink-muted">
          Keep the key safe. Values saved with it can&apos;t be read without it.
        </span>
      </div>
    </div>
  );
};
