"use client";

import { useEffect, useRef, useState } from "react";
import { formatValue } from "@/components/charts/format";
import { historyCode } from "@/components/charts/history-state";
import { Icon } from "@/components/icon";
import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Reveal } from "@/components/ui/reveal";
import { problemsOf, useAction } from "@/lib/api/action";
import { deleteStoredData } from "@/lib/api/observability";
import type { components } from "@/lib/api/schema";
import { useEscape } from "./escape";
import { SettingsCard } from "./layout";
import { totalOf } from "./storage";

type Observability = components["schemas"]["Observability"];

// The word the API wants typed before it empties the tables.
const WORD = "meridian";

// What a failed delete says: history's own states in its words, else the
// API's.
const failure = (
  error: unknown
): {
  error?: string;
  errors?: Record<string, string[]>;
} => {
  const code = historyCode(error);
  if (code === "off") {
    return {
      error: "History is off: there is no ClickHouse connected to empty."
    };
  }
  if (code === "unavailable") {
    return {
      error: "ClickHouse isn't answering, so nothing was deleted. Try again."
    };
  }
  return problemsOf(error);
};

const Confirm = ({
  o,
  onCancel
}: {
  o: Observability;
  onCancel: () => void;
}) => {
  const [typed, setTyped] = useState("");
  const input = useRef<HTMLInputElement>(null);
  useEscape(onCancel);
  useEffect(() => input.current?.focus(), []);
  const remove = useAction({
    run: () => deleteStoredData(typed.trim()),
    done: () => ({ notice: "Stored data deleted. Collection goes on." })
  });
  const state = failure(remove.error);
  const matches = typed.trim() === WORD;
  const size = o.ready ? `${formatValue(totalOf(o), "bytes")} of ` : "";
  return (
    <div
      className="flex items-start gap-2.5 rounded-tile border border-bad-line bg-bad-soft px-3.5 py-3"
      role="alertdialog"
      aria-label="Delete stored data"
      aria-describedby="delete-q"
    >
      <Icon name="warn" className="mt-0.5 text-bad" />
      <form
        className="flex min-w-0 flex-1 flex-col gap-2.5"
        onSubmit={(e) => {
          e.preventDefault();
          if (matches) remove.mutate(undefined, { onSuccess: onCancel });
        }}
      >
        <span id="delete-q" className="font-medium">
          Delete {size}metrics, logs and requests? This can&apos;t be undone.
        </span>
        {state.error && (
          <AlertBox tone="bad">
            <p>{state.error}</p>
          </AlertBox>
        )}
        <Field
          label={`Type ${WORD} to confirm`}
          name="confirm"
          errors={state.errors}
        >
          <input
            ref={input}
            type="text"
            name="confirm"
            id="confirm"
            className="max-w-70 font-mono"
            autoComplete="off"
            spellCheck={false}
            placeholder={WORD}
            value={typed}
            onChange={(e) => setTyped(e.currentTarget.value)}
          />
        </Field>
        <div className="flex flex-wrap gap-2">
          <Button
            type="submit"
            variant="danger"
            disabled={!matches || remove.isPending}
          >
            <Icon name="trash" />
            Delete stored data
          </Button>
          <Button type="button" variant="plain" onClick={onCancel}>
            Cancel
          </Button>
        </div>
      </form>
    </div>
  );
};

// DangerCard empties Meridian's tables in ClickHouse, once meridian is
// typed to confirm.
export const DangerCard = ({ o }: { o: Observability }) => {
  const [asking, setAsking] = useState(false);
  // The opener is gone while the confirm is open (as on the board), so
  // closing it hands focus back once the button is there again.
  const opener = useRef<HTMLButtonElement>(null);
  const refocus = useRef(false);
  useEffect(() => {
    if (!asking && refocus.current) {
      refocus.current = false;
      opener.current?.focus();
    }
  }, [asking]);
  const close = () => {
    refocus.current = true;
    setAsking(false);
  };
  return (
    <SettingsCard id="danger" title="Danger" danger>
      <div className="flex flex-col px-4 py-3.5">
        <div className="flex flex-wrap items-center gap-4">
          <div className="flex min-w-0 flex-[1_1_320px] flex-col gap-0.5">
            <span className="font-medium">Delete stored data</span>
            <span className="text-xs text-ink-muted">
              Empties Meridian&apos;s tables in ClickHouse: metrics, runtime
              logs, build logs and HTTP requests. Collection goes on. Build logs
              on deployment pages stay, from Meridian&apos;s own database.
            </span>
          </div>
          {!asking && (
            <Button
              ref={opener}
              type="button"
              variant="danger"
              onClick={() => setAsking(true)}
            >
              <Icon name="trash" />
              Delete stored data
            </Button>
          )}
        </div>
        <Reveal show={asking}>
          <div className="pt-3">
            <Confirm o={o} onCancel={close} />
          </div>
        </Reveal>
      </div>
    </SettingsCard>
  );
};
