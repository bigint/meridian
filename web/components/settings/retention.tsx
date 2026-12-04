"use client";

import { useEffect, useState } from "react";
import { Icon } from "@/components/icon";
import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import {
  field,
  Invalid,
  onSubmit,
  problemsOf,
  useAction
} from "@/lib/api/action";
import { putRetention } from "@/lib/api/database";
import type { components } from "@/lib/api/schema";

type ClickHouse = components["schemas"]["ClickHouseHealth"];

// days reads a whole number of days; anything else is left for the field
// error to name.
const days = (
  form: FormData,
  name: string,
  errors: Record<string, string[]>
) => {
  const text = field(form, name).trim();
  const n = Number(text);
  if (text === "" || !Number.isInteger(n)) {
    errors[name] = ["must be a whole number of days"];
  }
  return n;
};

const saveRetention = (form: FormData): Promise<void> => {
  const errors: Record<string, string[]> = {};
  const event_days = days(form, "event_days", errors);
  const metrics_days = days(form, "metrics_days", errors);
  if (Object.keys(errors).length > 0) throw new Invalid(errors);
  return putRetention({ event_days, metrics_days });
};

const DaysInput = ({
  name,
  value,
  autoFocus = false
}: {
  name: string;
  value: number;
  autoFocus?: boolean;
}) => {
  return (
    <div className="flex items-center gap-2">
      <input
        type="number"
        name={name}
        id={name}
        className="max-w-24 font-mono"
        min={1}
        max={365}
        step={1}
        required
        defaultValue={value}
        data-autofocus={autoFocus ? "" : undefined}
      />
      <span className="text-xs text-ink-muted">days</span>
    </div>
  );
};

// RetentionForm is the dialog's form. It exists only while the dialog is
// open, so it opens on the saved days every time.
const RetentionForm = ({
  ch,
  onClose,
  onBusy
}: {
  ch: ClickHouse;
  onClose: () => void;
  onBusy: (busy: boolean) => void;
}) => {
  const save = useAction({
    run: saveRetention,
    done: () => ({
      notice: ch.ready
        ? "Retention saved."
        : "Retention saved. ClickHouse applies it when it answers again."
    })
  });
  const state = problemsOf(save.error);
  const pending = save.isPending;
  useEffect(() => {
    onBusy(pending);
  }, [pending, onBusy]);
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={onSubmit((fields) =>
        save.mutate(fields, { onSuccess: onClose })
      )}
    >
      {state.error && (
        <AlertBox tone="bad" title="Not saved.">
          <p>{state.error}</p>
        </AlertBox>
      )}
      <Field
        label="Events"
        hint="Runtime logs, build logs and HTTP requests. 1–365, default 14."
        name="event_days"
        errors={state.errors}
      >
        <DaysInput name="event_days" value={ch.event_days} autoFocus />
      </Field>
      <Field
        label="Metrics"
        hint="Per-minute metrics and request counts behind the charts. 1–365, default 90."
        name="metrics_days"
        errors={state.errors}
      >
        <DaysInput name="metrics_days" value={ch.metrics_days} />
      </Field>
      <p className="text-xs text-ink-muted">
        10-second samples are kept 7 days either way. ClickHouse removes older
        rows as it merges.
      </p>
      <div className="flex flex-wrap justify-end gap-2">
        <Button
          type="button"
          variant="plain"
          size="small"
          disabled={pending}
          onClick={onClose}
        >
          Cancel
        </Button>
        <Button type="submit" variant="primary" size="small" disabled={pending}>
          {pending && (
            <Icon name="spinner" className="motion-safe:animate-spin" />
          )}
          Save
        </Button>
      </div>
    </form>
  );
};

// RetentionDialog sets how long ClickHouse keeps events and metrics. Saving
// applies it at once when ClickHouse answers, or when it answers again.
// Cancel, Escape or a save closes it and drops what was typed.
export const RetentionDialog = ({
  ch,
  open,
  onClose
}: {
  ch: ClickHouse;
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
      title="Retention"
      description="How long ClickHouse keeps history."
    >
      <RetentionForm ch={ch} onClose={onClose} onBusy={setBusy} />
    </Modal>
  );
};
