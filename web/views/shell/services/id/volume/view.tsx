import { Navigate } from "@tanstack/react-router";
import { formatValue } from "@/components/charts/format";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { TimeAgo } from "@/components/page";
import { VOLUME_NOTE } from "@/components/service/attach-volume-modal";
import { DangerCard } from "@/components/settings/danger-card";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { Field } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { can, useRole } from "@/lib/role";
import { attachVolume, removeVolume } from "../../changes";
import { useService, useServiceCrumbs } from "../frame";

export const ServiceVolumeView = () => {
  const service = useService();
  const writes = can(useRole(), "member");
  useServiceCrumbs("Volume");
  const volume = service.volume;
  const save = useAction({
    run: (form: FormData) => attachVolume(service.id, form),
    done: (made) => ({
      notice: made
        ? "Mounted at the new path. Its data stays."
        : "Saved. It goes out with the next deploy."
    })
  });
  const remove = useAction({
    run: () => removeVolume(service.id),
    done: () => ({
      notice: "Volume removed. Its node deletes the data once nothing uses it.",
      to: `/services/${service.id}`
    }),
    alert: true
  });
  const { error, errors } = problemsOf(save.error);
  if (!volume) {
    return <Navigate to="/services/$id" params={{ id: service.id }} replace />;
  }
  return (
    <div className="flex max-w-3xl flex-col gap-5">
      <Card as="section" aria-labelledby="h-volume">
        <CardHeader id="h-volume" title="Volume" />
        <CardBody>
          <Facts>
            <dt>Node</dt>
            <dd>
              {volume.node ? (
                <Link href={`/servers/${volume.node.id}`} className="font-mono">
                  {volume.node.name}
                </Link>
              ) : (
                <span className="text-ink-muted">
                  Picked on its first deploy
                </span>
              )}
            </dd>
            <dt>Used</dt>
            <dd>
              {volume.used_bytes === null ? (
                <Icon
                  name="spinner"
                  className="size-4 text-ink-muted motion-safe:animate-spin"
                  aria-label="Measuring"
                />
              ) : (
                formatValue(volume.used_bytes, "bytes")
              )}
            </dd>
            {volume.measured_at && (
              <>
                <dt>Measured</dt>
                <dd>
                  <TimeAgo time={volume.measured_at} />
                </dd>
              </>
            )}
          </Facts>
        </CardBody>
      </Card>
      {writes && (
        <Card as="section" aria-labelledby="h-mount">
          <CardHeader id="h-mount" title="Mount path" />
          <form
            key={volume.path}
            onSubmit={onSubmit((fields) => save.mutate(fields))}
          >
            <CardBody>
              {error && (
                <Alert tone="bad">
                  <p>{error}</p>
                </Alert>
              )}
              <Field
                label="Mount path"
                hint="Where its data is, inside the container. Changing it keeps the data."
                name="path"
                htmlFor="volume-path"
                errors={errors}
              >
                <input
                  id="volume-path"
                  name="path"
                  required
                  className="font-mono"
                  defaultValue={volume.path}
                  spellCheck={false}
                  autoComplete="off"
                />
              </Field>
            </CardBody>
            <CardFooter
              action={
                <Button
                  type="submit"
                  variant="primary"
                  size="small"
                  disabled={save.isPending}
                >
                  Save
                </Button>
              }
            >
              {VOLUME_NOTE}
            </CardFooter>
          </form>
        </Card>
      )}
      {writes && (
        <DangerCard
          id="remove-volume"
          title="Remove volume"
          what={`Remove the volume at ${volume.path}`}
          detail="Deploys without it. Its data is deleted for good."
          confirm={`Remove ${service.name}'s volume?`}
          confirmDetail="Its data is deleted for good. This can't be undone."
          typeToConfirm={service.name}
          button="Remove volume"
          pending={remove.isPending || remove.isSuccess}
          onConfirm={() => remove.mutate()}
        />
      )}
    </div>
  );
};
