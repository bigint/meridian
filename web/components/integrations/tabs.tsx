import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { useCrumbs } from "@/components/crumbs";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
import { queries } from "@/lib/api/queries";
import { DomainsCard } from "./domains-card";
import { ServiceCard } from "./service-card";
import { TunnelFacts } from "./tunnel";

// Without MERIDIAN_SECRETS_KEY Meridian can't read the keys it stored.
export const NoSecretsKey = () => {
  return (
    <Alert
      tone="bad"
      title="MERIDIAN_SECRETS_KEY is not set, so Meridian can't read the keys it stored"
    >
      <p>
        GitHub and Cloudflare are off until it is back: no builds from repos, no
        new domains. Set the same key you started with in the meridian
        container&apos;s environment, then restart it. If the key is lost, set a
        new one, make the GitHub App again and set the Cloudflare token again.
      </p>
    </Alert>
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
