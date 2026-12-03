"use client";

import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { useCrumbs } from "@/components/crumbs";
import { DomainsCard } from "@/components/integrations/domains-card";
import { KeysTable } from "@/components/integrations/keys-table";
import { ServiceCard } from "@/components/integrations/service-card";
import { TunnelFacts } from "@/components/integrations/tunnel";
import { AlertBox, PageTitle } from "@/components/page";
import { Pending } from "@/components/pending";
import { queries } from "@/lib/api/queries";

// Integrations: the keys Meridian reaches other services with, a card for
// each service and the keys themselves below.
export function IntegrationsView() {
  useCrumbs([{ label: "Integrations", href: "/integrations" }]);
  const read = useQuery(queries.integrations());
  if (!read.data) return <Pending queries={[read]} />;
  const { keys, can_keep, tunnels, domains } = read.data;
  const github = keys.find((it) => it.key === "GITHUB_PAT");
  const cloudflare = keys.find((it) => it.key === "CLOUDFLARE_API_TOKEN");

  return (
    <>
      <AutoRefresh />
      <header className="flex flex-col gap-1">
        <PageTitle>Integrations</PageTitle>
        <p className="max-w-3xl text-xs text-ink-muted">
          GitHub gives Meridian your repos to build. Cloudflare brings traffic
          in through one tunnel and keeps a DNS record for every domain you add
          to a service.
        </p>
      </header>
      {!can_keep && (
        <AlertBox
          tone="bad"
          title="MERIDIAN_SECRETS_KEY is not set, so Meridian can't read the tokens it stored"
        >
          <p>
            GitHub and Cloudflare are off until it is back: no builds from
            repos, no new domains. Set the same key you started with in the
            meridian container&apos;s environment, then restart it. If the key
            is lost, set a new one and paste both tokens again below.
          </p>
        </AlertBox>
      )}
      <section
        className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,26rem),1fr))] gap-4"
        aria-label="Connected services"
      >
        {github && (
          <ServiceCard
            it={github}
            name="GitHub"
            purpose="Repos to build, push events to deploy"
            icon="git_host"
            removeNote="Removing stops builds from repos; running services stay up."
            canKeep={can_keep}
          />
        )}
        {cloudflare && (
          <ServiceCard
            it={cloudflare}
            name="Cloudflare"
            purpose="Tunnel and DNS for service domains"
            icon="traffic"
            removeNote="Removing takes every service domain offline."
            canKeep={can_keep}
            extra={<TunnelFacts tunnels={tunnels} />}
          />
        )}
      </section>
      <DomainsCard domains={domains} />
      <KeysTable keys={keys} canKeep={can_keep} />
    </>
  );
}
