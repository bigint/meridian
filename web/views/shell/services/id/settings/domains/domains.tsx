import { useQuery } from "@tanstack/react-query";
import { ConfirmButton } from "@/components/confirm-button";
import { Link } from "@/components/link";
import { Badge } from "@/components/page";
import { Spinner, settled } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { addDomain, removeDomain } from "../../../changes";

type Service = components["schemas"]["ServiceDetail"];
type Dns = components["schemas"]["IntegrationDomain"]["dns"];

const DomainRow = ({
  serviceId,
  name,
  isPublic,
  dns
}: {
  serviceId: string;
  name: string;
  isPublic: boolean;
  dns: Dns | undefined;
}) => {
  const outside = dns === "outside";
  const remove = useAction({
    run: () => removeDomain(serviceId, name),
    alert: true,
    done: () => ({ notice: `${name} removed.` })
  });
  return (
    <li className="flex flex-wrap items-center gap-3 border-b border-line px-4 py-3 last:border-b-0">
      <div className="flex min-w-0 flex-[1_1_240px] flex-col gap-0.5">
        <a
          href={`https://${name}`}
          className="font-medium text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
          rel="noreferrer"
          target="_blank"
        >
          {name}
        </a>
        {outside && (
          <span className="text-xs text-ink-muted">
            In no zone the Cloudflare token sees, so Meridian makes no DNS
            record: send it to the tunnel yourself, such as a Cloudflare for
            SaaS hostname.
          </span>
        )}
      </div>
      {isPublic && <Badge tone="info">Public</Badge>}
      <ConfirmButton
        message={`Stop serving on ${name}?`}
        detail={
          outside
            ? "Meridian stops serving it."
            : "Meridian deletes its DNS record."
        }
        variant="plain-danger"
        size="small"
        disabled={remove.isPending}
        onConfirm={() => remove.mutate()}
      >
        Remove
      </ConfirmButton>
    </li>
  );
};

// Domains: where the service is served. One in a zone the Cloudflare token
// sees gets Meridian's DNS record; any other is served with none, for the
// owner to send to the tunnel. The first added is its public one. They take effect without a deploy,
// once Cloudflare is connected: before then they are saved and nothing
// resolves, which the card says.
export const Domains = ({ service }: { service: Service }) => {
  const integrations = useQuery(queries.integrations());
  const token = integrations.data?.keys.find(
    (it) => it.key === "CLOUDFLARE_API_TOKEN"
  );
  // Unknown until the read answers: then the card claims neither.
  const noCloudflare = token !== undefined && !token.set;
  const dnsOf = new Map(
    integrations.data?.domains.map((d) => [d.name, d.dns] as const)
  );
  const add = useAction({
    run: (form: FormData) => addDomain(service.id, form),
    done: () => ({
      notice: noCloudflare
        ? "Domain saved. It goes live once Cloudflare is connected."
        : "Domain added."
    })
  });
  const state = problemsOf(add.error);
  // A sentence the API answered with is the field's error too, so it is
  // tied to the input and announced.
  const errors =
    state.errors ?? (state.error ? { name: [state.error] } : undefined);
  // Whether Cloudflare is connected decides the warning at the top, so the
  // card waits for it rather than pushing the form down when it lands.
  if (!settled([integrations])) return <Spinner />;
  return (
    <Card
      as="section"
      id="domains"
      aria-labelledby="h-domains"
      className="min-w-0"
    >
      <CardHeader id="h-domains" title="Domains">
        <span className="text-xs font-normal text-ink-muted">
          Served through the shared Cloudflare tunnel
        </span>
      </CardHeader>
      {noCloudflare && (
        <div className="mx-4 mt-4">
          <Alert tone="warn">
            <p>
              These domains won&apos;t resolve until Cloudflare is connected.{" "}
              <Link
                className="text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
                href="/settings/cloudflare"
              >
                Add a Cloudflare token in Settings
              </Link>
            </p>
          </Alert>
        </div>
      )}
      {service.domains.length === 0 ? (
        <p className="px-4 pt-4 text-xs text-ink-muted">
          No domains yet. Add one to serve it on the web.
        </p>
      ) : (
        <ul>
          {service.domains.map((name, i) => (
            <DomainRow
              key={name}
              serviceId={service.id}
              name={name}
              isPublic={i === 0}
              dns={dnsOf.get(name)}
            />
          ))}
        </ul>
      )}
      <form
        onSubmit={onSubmit((fields, form) =>
          add.mutate(fields, { onSuccess: () => clear(form, "name") })
        )}
        className={cx(
          "flex flex-wrap items-start gap-2 p-4",
          service.domains.length > 0 && "border-t border-line"
        )}
      >
        <Field
          label="Add a domain"
          name="name"
          htmlFor="domain-name"
          errors={errors}
          className="flex-[1_1_240px]"
          hint="Every node serves it through the shared tunnel; nothing to open on your servers. In a zone the Cloudflare token sees, Meridian makes its DNS record."
        >
          <input
            type="text"
            id="domain-name"
            name="name"
            className="font-mono"
            placeholder="shop.example.com"
            autoComplete="off"
            spellCheck={false}
            required
          />
        </Field>
        {/* Level with the input, under the label's line. */}
        <Button type="submit" className="mt-5" disabled={add.isPending}>
          Add domain
        </Button>
      </form>
    </Card>
  );
};
