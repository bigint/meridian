"use client";

import Link from "next/link";
import { ConfirmButton } from "@/components/confirm-button";
import { FieldErrors } from "@/components/form-errors";
import { Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Hint } from "@/components/ui/field";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { addDomain, removeDomain } from "../changes";

type Service = components["schemas"]["ServiceDetail"];

// A card of the Settings tab: its title (an anchor the section nav links
// to), a line beside it, and its content.
export const SettingsCard = ({
  id,
  title,
  meta,
  danger = false,
  children
}: {
  id: string;
  title: string;
  meta?: React.ReactNode;
  danger?: boolean;
  children: React.ReactNode;
}) => {
  return (
    <section
      id={id}
      aria-labelledby={`h-${id}`}
      className={cx(
        "scroll-mt-20 rounded-tile border bg-canvas",
        danger ? "border-bad-line" : "border-line"
      )}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
        <h2 id={`h-${id}`} className="text-sm font-semibold">
          {title}
        </h2>
        {typeof meta === "string" ? (
          <span className="text-xs text-ink-muted">{meta}</span>
        ) : (
          meta
        )}
      </div>
      {children}
    </section>
  );
};

const DomainRow = ({
  serviceId,
  name,
  isPublic
}: {
  serviceId: number;
  name: string;
  isPublic: boolean;
}) => {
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
          className="font-medium text-accent hover:underline"
          rel="noreferrer"
          target="_blank"
        >
          {name}
        </a>
        <span className="text-xs text-ink-muted">
          {isPublic
            ? "Its public domain: MERIDIAN_PUBLIC_DOMAIN is set to it."
            : "Served through the shared tunnel."}
        </span>
      </div>
      {isPublic && <Badge tone="info">Public</Badge>}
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
};

// Domains: where the service is served, in any zone the Cloudflare token
// sees. The first added is its public one. They take effect without a deploy.
export const Domains = ({ service }: { service: Service }) => {
  const add = useAction({
    run: (form: FormData) => addDomain(service.id, form),
    done: () => ({
      notice: "Domain added. Its DNS record follows within a minute."
    })
  });
  const state = problemsOf(add.error);
  return (
    <SettingsCard
      id="domains"
      title="Domains"
      meta="Served through the shared Cloudflare tunnel"
    >
      {service.domains.length === 0 ? (
        <p className="px-4 pt-4 text-xs text-ink-faint">
          Not on the web yet: add a domain to serve it.
        </p>
      ) : (
        <ul>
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
        className={cx(
          "flex flex-col gap-1 p-4",
          service.domains.length > 0 && "border-t border-line"
        )}
      >
        <label
          htmlFor="domain-name"
          className="text-xs font-medium text-ink-muted"
        >
          Add a domain
        </label>
        <div className="flex flex-wrap gap-2">
          <input
            type="text"
            id="domain-name"
            name="name"
            className="flex-[1_1_240px] font-mono"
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
          <Link
            className="text-accent hover:underline"
            href="/settings/cloudflare"
          >
            CLOUDFLARE_API_TOKEN
          </Link>{" "}
          sees. Every node serves it through the shared tunnel; nothing to open
          on your servers.
        </Hint>
      </form>
    </SettingsCard>
  );
};
