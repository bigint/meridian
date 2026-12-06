import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { ConfirmButton } from "@/components/confirm-button";
import { useCrumbs } from "@/components/crumbs";
import { Icon, type IconName } from "@/components/icon";
import { Badge } from "@/components/page";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import type { Tone } from "@/components/ui/tone";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { deleteCloudflareToken } from "@/views/shell/settings/changes";
import { DomainsCard } from "./domains-card";
import { KeyModal } from "./key-modal";
import { Title } from "./parts";
import { TunnelFacts } from "./tunnel";

type Cloudflare = components["schemas"]["Cloudflare"];

// The tone and icon the token's state wears. A token that isn't set is quiet.
const looks: Record<NonNullable<Cloudflare["tone"]>, [Tone, IconName]> = {
  ok: ["ok", "in_sync"],
  warn: ["warn", "warn"],
  bad: ["bad", "bad"]
};

// Settings · Cloudflare: the token and how it is doing, the shared tunnel,
// and the DNS record Meridian keeps for every service domain.
export const CloudflareTab = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "Cloudflare", href: "/settings/cloudflare" }
  ]);
  const read = useQuery(queries.cloudflare());
  const remove = useAction({
    run: deleteCloudflareToken,
    alert: true,
    done: (left) => ({
      notice:
        left.length === 0
          ? "CLOUDFLARE_API_TOKEN removed."
          : `CLOUDFLARE_API_TOKEN removed. Delete these in Cloudflare yourself: ${left.join("; ")}.`
    })
  });
  const [editing, setEditing] = useState(false);
  const it = read.data;
  const [tone, icon]: [Tone, IconName] = it?.tone
    ? looks[it.tone]
    : ["mute", "unknown"];
  return (
    <SettingsTab title="Cloudflare">
      <AutoRefresh />
      {!it ? (
        <Pending queries={[read]} />
      ) : (
        <>
          <Card className="flex flex-col">
            <CardHeader
              title={
                <Title
                  icon="traffic"
                  name="Cloudflare"
                  purpose="Tunnel and DNS for service domains"
                />
              }
            >
              <Badge tone={tone}>
                <Icon name={icon} />
                {it.status ?? (it.token_set ? "Set" : "Not connected")}
              </Badge>
            </CardHeader>
            <div className="flex-1">
              <CardBody>
                <Facts>
                  <dt>Token</dt>
                  <dd>
                    {it.token_set
                      ? "Set, sealed and never shown again"
                      : "Not set"}
                  </dd>
                  <TunnelFacts tunnel={it.tunnel} />
                  {it.problems.length > 0 && (
                    <>
                      <dt>Problems</dt>
                      <dd className="flex flex-col gap-1 text-bad">
                        {it.problems.map((problem) => (
                          <span key={problem}>{problem}</span>
                        ))}
                      </dd>
                    </>
                  )}
                </Facts>
              </CardBody>
            </div>
            <CardFooter>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  size="small"
                  variant={it.token_set ? "default" : "primary"}
                  aria-haspopup="dialog"
                  onClick={() => setEditing(true)}
                >
                  {it.token_set ? "Replace token" : "Set token"}
                </Button>
                {it.token_set && (
                  <>
                    <ConfirmButton
                      message="Remove CLOUDFLARE_API_TOKEN?"
                      detail="Meridian deletes the tunnel and DNS records it made, and services lose their domains."
                      variant="danger"
                      size="small"
                      disabled={remove.isPending}
                      onConfirm={() => remove.mutate()}
                    >
                      Remove
                    </ConfirmButton>
                    <span className="ms-auto">
                      Removing takes every service domain offline.
                    </span>
                  </>
                )}
              </div>
            </CardFooter>
            <KeyModal
              set={it.token_set}
              open={editing}
              onClose={() => setEditing(false)}
            />
          </Card>
          <DomainsCard domains={it.domains} />
        </>
      )}
    </SettingsTab>
  );
};
