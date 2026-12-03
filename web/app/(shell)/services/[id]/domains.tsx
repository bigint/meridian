"use client";

import Link from "next/link";
import { ConfirmButton } from "@/components/confirm-button";
import { FieldErrors } from "@/components/form-errors";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Hint } from "@/components/ui/field";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { addDomain, removeDomain } from "../changes";

type Service = components["schemas"]["ServiceDetail"];

function DomainLink({ name }: { name: string }) {
  return (
    <a
      href={`https://${name}`}
      className="font-mono text-xs hover:underline"
      rel="noreferrer"
      target="_blank"
    >
      {name}
    </a>
  );
}

function DomainRow({
  serviceId,
  name,
  isPublic
}: {
  serviceId: number;
  name: string;
  isPublic: boolean;
}) {
  const remove = useAction({
    run: () => removeDomain(serviceId, name),
    alert: true,
    done: () => ({ notice: `${name} removed.` })
  });
  return (
    <li className="flex items-center justify-between gap-2">
      <span className="flex items-center gap-2">
        <DomainLink name={name} />
        {isPublic && (
          <span
            className="text-xs text-ink-muted"
            title="MERIDIAN_PUBLIC_DOMAIN is set to it"
          >
            Public
          </span>
        )}
      </span>
      <ConfirmButton
        message={`Stop serving the service on ${name}? Meridian deletes its DNS record.`}
        variant="plain-danger"
        size="small"
        disabled={remove.isPending}
        onConfirm={() => remove.mutate()}
      >
        Remove
      </ConfirmButton>
    </li>
  );
}

// Domains: where the service is served, in any zone the Cloudflare token
// sees. The first added is its public one. They take effect without a deploy.
export function Domains({ service }: { service: Service }) {
  const add = useAction({
    run: (form: FormData) => addDomain(service.id, form),
    done: () => ({
      notice: "Domain added. Its DNS record follows within a minute."
    })
  });
  const state = problemsOf(add.error);
  return (
    <Card as="section" aria-labelledby="settings-domains">
      <CardHeader>
        <h2 id="settings-domains" className="text-sm font-semibold">
          Domains
        </h2>
      </CardHeader>
      <CardBody>
        {service.domains.length === 0 ? (
          <p className="text-xs text-ink-faint">
            Not on the web yet: add a domain to serve it.
          </p>
        ) : (
          <ul className="flex flex-col gap-2">
            {service.domains.map((name, i) => (
              <DomainRow
                key={name}
                serviceId={service.id}
                name={name}
                isPublic={i === 0}
              />
            ))}
          </ul>
        )}
        <form
          onSubmit={onSubmit((fields, form) =>
            add.mutate(fields, { onSuccess: () => clear(form, "name") })
          )}
          className="flex flex-col gap-1"
        >
          <label htmlFor="domain-name" className="sr-only">
            Domain
          </label>
          <div className="flex gap-2">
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
            <Button type="submit" disabled={add.isPending}>
              Add domain
            </Button>
          </div>
          {state.error && <p className="text-xs text-bad">{state.error}</p>}
          <FieldErrors errors={state.errors} name="name" />
          <Hint>
            In any zone the{" "}
            <Link className="text-accent hover:underline" href="/integrations">
              CLOUDFLARE_API_TOKEN
            </Link>{" "}
            sees. Every node serves it through the shared tunnel.
          </Hint>
        </form>
      </CardBody>
    </Card>
  );
}
