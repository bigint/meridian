import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { Flag } from "@/components/flag";
import { FieldErrors } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { Spinner } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Check, Field } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { attachVolume } from "@/views/shell/services/changes";

export const VOLUME_NOTE =
  "A service with a volume runs one copy in one region and restarts on deploy.";

// Only a service on more than one copy asks which region keeps the volume.
const RegionPicker = ({ serviceId }: { serviceId: string }) => {
  const service = useQuery(queries.service(serviceId));
  const regions = useQuery(queries.regions());
  if (!service.data || !regions.data) return <Spinner />;
  const on = service.data.regions;
  if (on.length < 2 && !on.some((w) => w.count > 1)) return null;
  const choices = regions.data.filter((r) =>
    on.some((w) => w.region === r.code)
  );
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-2 text-sm font-medium">Region that keeps it</legend>
      {choices.map((r) => (
        <Check key={r.code} align="center">
          <input type="radio" name="region" value={r.code} required />
          <span className="inline-flex min-w-0 items-center gap-2">
            <Flag code={r.country} />
            <span className="font-mono">{r.code}</span>
            <span className="truncate text-ink-muted">{r.city}</span>
          </span>
        </Check>
      ))}
      <p className="text-sm text-ink-muted">It runs one copy there.</p>
    </fieldset>
  );
};

const AttachForm = ({
  projectId,
  serviceId,
  onClose,
  onBusy
}: {
  projectId: string;
  serviceId?: string;
  onClose: () => void;
  onBusy: (busy: boolean) => void;
}) => {
  const project = useQuery({
    ...queries.project(projectId),
    enabled: !serviceId
  });
  const choices = (project.data?.services ?? []).filter((s) => !s.volume);
  const [picked, setPicked] = useState(serviceId ?? "");
  const target = serviceId ?? (picked || choices[0]?.id || "");
  const attach = useAction({
    run: (form: FormData) => attachVolume(target, form),
    done: (made) =>
      made
        ? { notice: "Volume attached.", to: `/services/${target}/volume` }
        : { notice: "Saved. It goes out with the next deploy." }
  });
  const { error, errors } = problemsOf(attach.error);
  const pending = attach.isPending;
  useEffect(() => {
    onBusy(pending);
  }, [pending, onBusy]);
  if (!serviceId && !project.data) return <Spinner />;
  if (!target) {
    return (
      <p className="text-sm text-ink-muted">Every service here has a volume.</p>
    );
  }
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={onSubmit((fields) =>
        attach.mutate(fields, { onSuccess: onClose })
      )}
    >
      {error && (
        <Alert tone="bad">
          <p>{error}</p>
        </Alert>
      )}
      {!serviceId && (
        <Field label="Service" name="service" htmlFor="volume-service">
          <select
            id="volume-service"
            value={target}
            onChange={(e) => setPicked(e.currentTarget.value)}
          >
            {choices.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      <Field
        label="Mount path"
        hint="Where its data is, inside the container."
        name="path"
        htmlFor="volume-path"
        errors={errors}
      >
        <input
          id="volume-path"
          name="path"
          required
          className="font-mono"
          placeholder="/data"
          spellCheck={false}
          autoComplete="off"
          data-autofocus=""
        />
      </Field>
      <RegionPicker key={target} serviceId={target} />
      <FieldErrors errors={errors} name="region" />
      <p className="text-sm text-ink-muted">{VOLUME_NOTE}</p>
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
          Attach volume
        </Button>
      </div>
    </form>
  );
};

export const AttachVolumeModal = ({
  open,
  onClose,
  projectId,
  serviceId
}: {
  open: boolean;
  onClose: () => void;
  projectId: string;
  serviceId?: string;
}) => {
  // Cancel and Escape wait while it attaches, so a refusal shows in the form.
  const [busy, setBusy] = useState(false);
  return (
    <Modal
      open={open}
      busy={busy}
      onClose={onClose}
      title="Attach volume"
      description="Data in it stays across deploys and restarts."
    >
      {open && (
        <AttachForm
          projectId={projectId}
          serviceId={serviceId}
          onClose={onClose}
          onBusy={setBusy}
        />
      )}
    </Modal>
  );
};
