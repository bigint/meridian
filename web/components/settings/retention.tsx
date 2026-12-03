"use client";

import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import {
  field,
  Invalid,
  onSubmit,
  problemsOf,
  useAction
} from "@/lib/api/action";
import { putRetention } from "@/lib/api/observability";
import type { components } from "@/lib/api/schema";
import { CardBody, CardFoot, SettingsCard } from "./layout";

type Observability = components["schemas"]["Observability"];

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

const DaysInput = ({ name, value }: { name: string; value: number }) => {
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
      />
      <span className="text-xs text-ink-muted">days</span>
    </div>
  );
};

// RetentionCard sets how long ClickHouse keeps events and metrics. Saving
// applies it at once when ClickHouse answers, or when it answers again.
export const RetentionCard = ({ o }: { o: Observability }) => {
  const save = useAction({
    run: saveRetention,
    done: () => ({
      notice: o.ready
        ? "Retention saved."
        : "Retention saved. ClickHouse applies it when it answers again."
    })
  });
  const state = problemsOf(save.error);
  return (
    <SettingsCard id="retention" title="Retention">
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <CardBody>
          {state.error && (
            <AlertBox tone="bad">
              <p>{state.error}</p>
            </AlertBox>
          )}
          <div className="grid max-w-160 grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-3">
            <Field
              label="Events"
              hint="Runtime logs, build logs and HTTP requests. 1–365, default 14."
              name="event_days"
              errors={state.errors}
            >
              <DaysInput name="event_days" value={o.event_days} />
            </Field>
            <Field
              label="Metrics"
              hint="Per-minute metrics and request counts behind the charts. 1–365, default 90."
              name="metrics_days"
              errors={state.errors}
            >
              <DaysInput name="metrics_days" value={o.metrics_days} />
            </Field>
          </div>
        </CardBody>
        <CardFoot>
          <Button
            type="submit"
            variant="primary"
            size="small"
            disabled={save.isPending}
          >
            Save
          </Button>
          <span>
            10-second samples are kept 7 days either way. ClickHouse removes
            older rows as it merges.
          </span>
        </CardFoot>
      </form>
    </SettingsCard>
  );
};
