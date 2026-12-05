"use client";

import { useState } from "react";
import { ConfirmButton } from "@/components/confirm-button";
import { Icon } from "@/components/icon";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { UnsavedGuard } from "@/components/unsaved-guard";
import { problemsOf, useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { pluralize, toSentence } from "@/lib/text";
import { saveVariables } from "../changes";
import {
  formOf,
  fromEnv,
  problemsIn,
  type Row,
  rowsOf,
  sameVars,
  toEnv,
  varsOf
} from "./env";
import { HowTheyReach } from "./how-they-reach";
import { RawEditor } from "./raw-editor";
import { VariablesTable } from "./variables-table";

type Service = components["schemas"]["ServiceDetail"];
type Mode = "table" | "raw";

// The Variables tab: an editable table (or the raw .env), values hidden
// until shown. Saving stages them; they deploy with the next Deploy.
export const Variables = ({
  service,
  vars,
  readAt
}: {
  service: Service;
  vars: Record<string, string>;
  // When vars were read (the query's dataUpdatedAt): a newer read either
  // re-seeds an untouched editor or, over edits, says they changed.
  readAt: number;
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
  const [rows, setRows] = useState<Row[]>(() => rowsOf(vars));
  // The saved variables the edits started from, and the read they came in.
  const [base, setBase] = useState(vars);
  const [seenAt, setSeenAt] = useState(readAt);
  // Whether the saved variables changed under edits made here.
  const [elsewhere, setElsewhere] = useState(false);
  if (readAt !== seenAt) {
    setSeenAt(readAt);
    const mine = varsOf(rows);
    if (sameVars(mine, vars)) {
      // What is here is what was saved (this page's own save): nothing
      // to take in.
      setBase(vars);
      setElsewhere(false);
    } else if (mode === "table" && sameVars(mine, base)) {
      // Untouched: show what is saved now.
      setRows(rowsOf(vars));
      setShown(new Set());
      setBase(vars);
    } else if (!sameVars(vars, base)) {
      setElsewhere(true);
    }
  }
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
  const changed = service.variables_changed;
  // A name's errors come under vars.<name>. The table shows them on the
  // name's row; the raw editor has no rows, so they are listed above it.
  const listed = Object.entries(state.errors ?? {}).filter(
    ([key]) => mode === "raw" || !key.startsWith("vars.")
  );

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
  // What leaving now would lose: the variables the edits add, change or
  // remove against the saved ones (read from the raw text while that is
  // what is edited), or raw text that doesn't read as variables yet.
  const mine = varsOf(mode === "raw" && showAll ? fromEnv(raw).rows : rows);
  const unsaved = [
    ...new Set([...Object.keys(mine), ...Object.keys(base)])
  ].filter((name) => mine[name] !== base[name]).length;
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
      <UnsavedGuard
        dirty={unsaved > 0 || dirty}
        message={
          unsaved > 0
            ? `Leave without saving ${pluralize(unsaved, "variable change")}?`
            : "Leave without saving the raw .env changes?"
        }
      />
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
              Filter by name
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
                  message="Drop the raw .env changes?"
                  detail="The table comes back as it was before these edits."
                  confirmLabel="Drop changes"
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
          <Alert tone="bad">
            <p>{state.error}</p>
          </Alert>
        )}
        {rawErrors.length > 0 && (
          <Alert tone="bad" title="Meridian didn't read the variables">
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
          </Alert>
        )}
        {listed.length > 0 && (
          <Alert tone="bad" title="Meridian didn't save the variables">
            <ul>
              {listed.map(([key, messages]) => (
                <li key={key}>
                  {key.replace(/^vars\./, "")} {toSentence(messages)}
                </li>
              ))}
            </ul>
          </Alert>
        )}

        {elsewhere && (
          <Alert tone="warn" title="Changed elsewhere">
            <p>
              The saved variables changed since this page read them. Saving
              replaces them with what is here.
            </p>
          </Alert>
        )}

        {mode === "table" ? (
          <VariablesTable
            rows={rows}
            showAll={showAll}
            shown={shown}
            query={query}
            changed={changed}
            errors={state.errors}
            onToggle={(key) => {
              const next = new Set(shown);
              if (next.has(key)) next.delete(key);
              else next.add(key);
              setShown(next);
            }}
            onChange={update}
            onRemove={(key) => setRows(rows.filter((r) => r.key !== key))}
            onClearQuery={() => setQuery("")}
          />
        ) : (
          <RawEditor
            rows={rows}
            showAll={showAll}
            raw={raw}
            onChange={(text) => {
              setRaw(text);
              setRawErrors([]);
            }}
          />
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
    <Alert tone="bad" title="Variables can't be saved">
      <p className="text-xs">
        <span className="font-mono">MERIDIAN_SECRETS_KEY</span> isn&apos;t set,
        so Meridian can&apos;t encrypt values. Set it in Meridian&apos;s
        environment and restart Meridian:
      </p>
      <code className="block rounded-card border border-line bg-surface px-3 py-2.5 font-mono text-xs">
        openssl rand -base64 32
      </code>
      <p className="text-xs text-ink-muted">
        Keep the key safe. Values saved with it can&apos;t be read without it.
      </p>
    </Alert>
  );
};
