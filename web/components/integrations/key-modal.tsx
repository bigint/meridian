"use client";

import { useEffect, useRef, useState } from "react";
import { Icon } from "@/components/icon";
import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { problemsOf } from "@/lib/api/action";
import { toSentence } from "@/lib/text";
import { examples, type Integration, unlocks, useSaveKey, what } from "./keys";

// Keeps password managers from offering this site's sign-in, or a new
// password, for a token that belongs to another service.
const noManager = {
  "data-1p-ignore": "",
  "data-lpignore": "true",
  "data-bwignore": ""
} as const;

// KeyForm is the modal's form: one password field for the token, checked
// with its service on Save. It exists only while the modal is open.
const KeyForm = ({
  it,
  onClose,
  onBusy
}: {
  it: Integration;
  onClose: () => void;
  onBusy: (busy: boolean) => void;
}) => {
  const input = useRef<HTMLInputElement>(null);
  const save = useSaveKey(it, input);
  const state = problemsOf(save.error);
  const others = Object.entries(state.errors ?? {}).filter(
    ([name]) => name !== "value"
  );
  const invalid = Boolean(state.errors?.value);
  const pending = save.isPending;
  useEffect(() => {
    onBusy(pending);
  }, [pending, onBusy]);
  const id = `value-${it.key}`;
  return (
    // POST, so a submit before the page is ready never puts the token in the
    // address.
    <form
      method="post"
      autoComplete="off"
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate(undefined, { onSuccess: onClose });
      }}
    >
      {(state.error || others.length > 0) && (
        <AlertBox tone="bad" title="Not saved.">
          {state.error && <p>{state.error}</p>}
          {others.map(([name, messages]) => (
            <p key={name}>
              {name === "base" ? "" : `${name} `}
              {toSentence(messages)}
            </p>
          ))}
        </AlertBox>
      )}
      <Field
        label={<span className="font-mono">{it.key}</span>}
        hint={`${what[it.key] ?? "Token"}. Meridian checks it, then seals it; it is never shown again.`}
        name="value"
        htmlFor={id}
        errors={state.errors}
      >
        <input
          ref={input}
          type="password"
          name="value"
          id={id}
          required
          className="max-w-none font-mono"
          placeholder={examples[it.key] ?? ""}
          {...noManager}
          autoComplete="new-password"
          spellCheck={false}
          aria-invalid={invalid || undefined}
          data-autofocus=""
        />
      </Field>
      <div className="flex flex-wrap justify-end gap-2">
        <Button
          type="button"
          variant="plain"
          size="small"
          disabled={save.isPending}
          onClick={onClose}
        >
          Cancel
        </Button>
        <Button
          type="submit"
          variant="primary"
          size="small"
          disabled={save.isPending}
        >
          {save.isPending && (
            <Icon name="spinner" className="motion-safe:animate-spin" />
          )}
          Save
        </Button>
      </div>
    </form>
  );
};

// KeyModal sets or replaces a key stored in the database. Closing it, by
// Cancel, Escape or a save, drops what was typed.
export const KeyModal = ({
  it,
  name,
  open,
  onClose
}: {
  it: Integration;
  // The service, as the card names it.
  name: string;
  open: boolean;
  onClose: () => void;
}) => {
  // Cancel and Escape wait while a save runs, so a late refusal shows in the
  // form instead of vanishing with it.
  const [busy, setBusy] = useState(false);
  return (
    <Modal
      open={open}
      busy={busy}
      onClose={onClose}
      title={it.set ? `Replace the ${name} token` : `Set the ${name} token`}
      description={unlocks[it.key]}
    >
      <KeyForm it={it} onClose={onClose} onBusy={setBusy} />
    </Modal>
  );
};
