import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { ConfirmButton } from "@/components/confirm-button";
import { DnsRecords } from "@/components/dns-records";
import { Link } from "@/components/link";
import { Badge } from "@/components/page";
import { PendingPart, settled } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import type { Tone } from "@/components/ui/tone";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type {
  CertificateState,
  ServiceDetail,
  ServiceDomain
} from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { useCan } from "@/lib/role";
import { timeAgoInWords } from "@/lib/time";
import { addDomain, checkDomain, removeDomain } from "../../../changes";

const looks: Record<CertificateState, [Tone, string]> = {
  waiting_for_dns: ["warn", "Waiting for DNS"],
  issuing: ["info", "Getting a certificate"],
  issued: ["ok", "Live"],
  failed: ["bad", "Gave up"]
};

const linkLook =
  "text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current";

// What the certificate is doing, in a line under the domain.
const certificateNote = (domain: ServiceDomain, now: Date): string | null => {
  const certificate = domain.certificate;
  if (!certificate) return null;
  const next = certificate.next_try_at
    ? new Date(certificate.next_try_at)
    : null;
  const when =
    next && next > now
      ? `Meridian looks again in ${timeAgoInWords(now, next)}.`
      : "";
  switch (certificate.state) {
    case "waiting_for_dns":
      return `It doesn't reach Meridian yet: set the record below at its DNS host. ${when}`.trim();
    case "issuing":
      return "It reaches Meridian. Let's Encrypt is checking it.";
    case "issued":
      return certificate.not_after
        ? `HTTPS until ${new Date(certificate.not_after).toLocaleDateString()}, renewed a month before.`
        : null;
    case "failed":
      return "Meridian stopped trying after 72 hours. Fix its DNS, then check it again.";
    default:
      return null;
  }
};

const DomainRow = ({
  serviceId,
  domain,
  isPublic,
  writes
}: {
  writes: boolean;
  serviceId: string;
  domain: ServiceDomain;
  isPublic: boolean;
}) => {
  const name = domain.name;
  const remove = useAction({
    run: () => removeDomain(serviceId, name),
    alert: true,
    done: () => ({ notice: `${name} removed.` })
  });
  const check = useAction({
    run: () => checkDomain(serviceId, name),
    alert: true,
    done: () => ({ notice: `Meridian is looking at ${name} now.` })
  });
  const certificate = domain.certificate;
  const [tone, label]: [Tone, string] = certificate
    ? looks[certificate.state]
    : ["mute", "No edge address"];
  const live = certificate?.state === "issued";
  const note = certificateNote(domain, new Date());
  return (
    <li className="flex flex-col gap-3 border-b border-line px-4 py-3 last:border-b-0">
      <div className="flex flex-wrap items-center gap-3">
        <div className="flex min-w-0 flex-[1_1_240px] flex-col gap-0.5">
          <a
            href={`https://${name}`}
            className={cx("font-medium", linkLook)}
            rel="noreferrer"
            target="_blank"
          >
            {name}
          </a>
          {note && <span className="text-xs text-ink-muted">{note}</span>}
          {certificate?.last_error && !live && (
            <span className="text-xs text-bad wrap-anywhere">
              {certificate.last_error}
            </span>
          )}
        </div>
        {isPublic && <Badge tone="info">Public</Badge>}
        <Badge tone={tone}>{label}</Badge>
        {writes && certificate && !live && (
          <Button
            type="button"
            size="small"
            disabled={check.isPending}
            onClick={() => check.mutate()}
          >
            Check now
          </Button>
        )}
        {writes && (
          <ConfirmButton
            message={`Stop serving on ${name}?`}
            detail="Meridian stops serving it and deletes its certificate. Its DNS record stays at its DNS host."
            variant="plain-danger"
            size="small"
            disabled={remove.isPending}
            onConfirm={() => remove.mutate()}
          >
            Remove
          </ConfirmButton>
        )}
      </div>
      {!live && domain.records.length > 0 && (
        <div className="flex flex-col gap-2">
          <DnsRecords
            records={domain.records}
            label={`DNS record for ${name}`}
          />
          {domain.anchors.length > 0 && (
            <details className="text-xs text-ink-muted">
              <summary className="cursor-pointer">
                DNS host has no ALIAS or CNAME flattening?
              </summary>
              <p className="my-2">
                Add these A records instead. They are the nameservers&apos;
                addresses, so they change when the nameservers do.
              </p>
              <DnsRecords
                records={domain.anchors}
                label={`A records for ${name}`}
              />
            </details>
          )}
        </div>
      )}
    </li>
  );
};

export const Domains = ({ service }: { service: ServiceDetail }) => {
  const writes = useCan("member");
  const domains = useQuery(queries.serviceDomains(service.id));
  const edge = useQuery(queries.edge());
  // Unknown until the read answers: then the card claims neither.
  const noEdge = edge.data !== undefined && edge.data.address === null;
  const add = useAction({
    run: (form: FormData) => addDomain(service.id, form),
    done: () => ({
      notice: noEdge
        ? "Domain saved. It goes live once the edge address is set."
        : "Domain added. Set its DNS record to put it live."
    })
  });
  const state = problemsOf(add.error);
  const errors =
    state.errors ?? (state.error ? { name: [state.error] } : undefined);
  if (!domains.data || !settled([edge]))
    return <PendingPart queries={[domains]} what="the domains" />;
  const list = domains.data;
  return (
    <Card
      as="section"
      id="domains"
      aria-labelledby="h-domains"
      className="min-w-0"
    >
      <AutoRefresh topics={["settings", `service:${service.id}`]} />
      <CardHeader id="h-domains" title="Domains">
        <span className="text-xs font-normal text-ink-muted">
          Served by the nearest edge, on to the nearest region that runs the
          service.
        </span>
      </CardHeader>
      {noEdge && (
        <div className="mx-4 mt-4">
          <Alert tone="warn">
            <p>
              These domains won&apos;t resolve until Meridian has an edge
              address.{" "}
              <Link className={linkLook} href="/settings/edge">
                Set it in Settings
              </Link>
            </p>
          </Alert>
        </div>
      )}
      {list.length === 0 ? (
        <p className="px-4 pt-4 text-xs text-ink-muted">
          No domains yet. Add one to serve it on the web.
        </p>
      ) : (
        <ul>
          {list.map((domain) => (
            <DomainRow
              key={domain.name}
              serviceId={service.id}
              domain={domain}
              isPublic={domain.name === service.domains[0]}
              writes={writes}
            />
          ))}
        </ul>
      )}
      {writes && (
        <form
          onSubmit={onSubmit((fields, form) =>
            add.mutate(fields, { onSuccess: () => clear(form, "name") })
          )}
          className={cx(
            "flex flex-wrap items-start gap-2 p-4",
            list.length > 0 && "border-t border-line"
          )}
        >
          <Field
            label="Add a domain"
            name="name"
            htmlFor="domain-name"
            errors={errors}
            className="flex-[1_1_240px]"
            hint="Point it at the edge address with one record at its DNS host. Meridian gets its certificate once it does."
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
          <Button type="submit" className="mt-5" disabled={add.isPending}>
            Add domain
          </Button>
        </form>
      )}
    </Card>
  );
};
