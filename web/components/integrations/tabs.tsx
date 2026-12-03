"use client";

import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { useCrumbs } from "@/components/crumbs";
import { AlertBox } from "@/components/page";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { queries } from "@/lib/api/queries";
import { DomainsCard } from "./domains-card";
import { ServiceCard } from "./service-card";
import { TunnelFacts } from "./tunnel";

// Without MERIDIAN_SECRETS_KEY Meridian can't read the tokens it stored.
const NoSecretsKey = () => {
  return (
    <AlertBox
      tone="bad"
      title="MERIDIAN_SECRETS_KEY is not set, so Meridian can't read the tokens it stored"
    >
      <p>
        GitHub and Cloudflare are off until it is back: no builds from repos, no
        new domains. Set the same key you started with in the meridian
        container&apos;s environment, then restart it. If the key is lost, set a
        new one and set both tokens again.
      </p>
    </AlertBox>
  );
};

// Settings · GitHub: the token Meridian reads your repositories with.
export const GitHubTab = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "GitHub", href: "/settings/github" }
  ]);
  const read = useQuery(queries.integrations());
  const github = read.data?.keys.find((it) => it.key === "GITHUB_PAT");
  return (
    <SettingsTab title="GitHub">
      <AutoRefresh />
      {!read.data ? (
        <Pending queries={[read]} />
      ) : (
        <>
          {!read.data.can_keep && <NoSecretsKey />}
          {github && (
            <ServiceCard
              it={github}
              name="GitHub"
              purpose="Repos to build, push events to deploy"
              icon="git_host"
              removeNote="Removing stops builds from repos, unless GITHUB_PAT is set in the environment; running services stay up."
              canKeep={read.data.can_keep}
            />
          )}
        </>
      )}
    </SettingsTab>
  );
};

// Settings · Cloudflare: the token, the shared tunnel, and the DNS record
// Meridian keeps for every service domain.
export const CloudflareTab = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "Cloudflare", href: "/settings/cloudflare" }
  ]);
  const read = useQuery(queries.integrations());
  const cloudflare = read.data?.keys.find(
    (it) => it.key === "CLOUDFLARE_API_TOKEN"
  );
  return (
    <SettingsTab title="Cloudflare">
      <AutoRefresh />
      {!read.data ? (
        <Pending queries={[read]} />
      ) : (
        <>
          {!read.data.can_keep && <NoSecretsKey />}
          {cloudflare && (
            <ServiceCard
              it={cloudflare}
              name="Cloudflare"
              purpose="Tunnel and DNS for service domains"
              icon="traffic"
              removeNote="Removing takes every service domain offline."
              canKeep={read.data.can_keep}
              extra={<TunnelFacts tunnels={read.data.tunnels} />}
            />
          )}
          <DomainsCard domains={read.data.domains} />
        </>
      )}
    </SettingsTab>
  );
};
