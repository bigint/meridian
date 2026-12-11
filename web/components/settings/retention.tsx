import { useEffect, useState } from "react";
import { Icon } from "@/components/icon";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { field, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { putRetention } from "@/lib/api/database";
import type { ClickHouseHealth } from "@/lib/api/types";

const saveRetention = (form: FormData): Promise<void> => {
  return putRetention({
    event_days: Number(field(form, "event_days")),
    metrics_days: Number(field(form, "metrics_days"))
  });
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

// Mounted only while open, so it starts from the saved days.
const RetentionForm = ({
  ch,
  onClose,
  onBusy
}: {
  ch: ClickHouseHealth;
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
        <Alert tone="bad" title="Not saved.">
          <p>{state.error}</p>
        </Alert>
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

export const RetentionDialog = ({
  ch,
  open,
  onClose
}: {
  ch: ClickHouseHealth;
  open: boolean;
  onClose: () => void;
}) => {
  // Cancel and Escape wait during a save so a late refusal shows in the form.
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
