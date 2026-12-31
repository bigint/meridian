import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { Flag } from "@/components/flag";
import { countryOf } from "@/components/fleet";
import { FieldErrors } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { PendingPart } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Check, Field } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { attachVolume } from "@/views/shell/services/changes";

export const VOLUME_NOTE =
  "A service with a volume runs on one node and restarts on deploy.";

// Only a service on more than one node asks which keeps the volume.
const NodePicker = ({ serviceId }: { serviceId: string }) => {
  const service = useQuery(queries.service(serviceId));
  const servers = useQuery(queries.servers());
  if (!service.data || !servers.data)
    return <PendingPart queries={[service, servers]} what="its nodes" />;
  // Staged nodes count: it runs there on its next deploy.
  const on = service.data.draft_node_ids ?? service.data.node_ids;
  if (on.length < 2) return null;
  const nodes = servers.data.servers.filter((s) => on.includes(s.id));
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-2 text-sm font-medium">Node that keeps it</legend>
      {nodes.map((n) => {
        const country = countryOf(n);
        return (
          <Check key={n.id} align="center">
            <input type="radio" name="node" value={n.id} required />
            <span className="inline-flex min-w-0 items-center gap-2">
              {country && <Flag code={country} />}
              <span className="font-mono">{n.name}</span>
              {n.labels.city && (
                <span className="truncate text-ink-muted">{n.labels.city}</span>
              )}
            </span>
          </Check>
        );
      })}
      <p className="text-sm text-ink-muted">The others stop running it.</p>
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
  if (!serviceId && !project.data)
    return <PendingPart queries={[project]} what="the services" />;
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
      <NodePicker key={target} serviceId={target} />
      <FieldErrors errors={errors} name="node_id" />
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
      <AttachForm
        projectId={projectId}
        serviceId={serviceId}
        onClose={onClose}
        onBusy={setBusy}
      />
    </Modal>
  );
};
