"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { Icon, type IconName } from "@/components/icon";
import { Badge, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { Card, CardFooter } from "@/components/ui/card";
import { Row, RowBody, RowMeta, RowTitle, RowTrail } from "@/components/ui/row";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";

type Connections = components["schemas"]["Connections"];

type Integration = {
  icon: IconName;
  name: string;
  href: string;
  status: string;
  tone?: "ok" | "bad";
  detail: React.ReactNode;
};

function github({ mode, app_id }: Connections["github"]): Integration {
  const base = {
    icon: "git_host" as const,
    name: "GitHub",
    href: "/integrations/github"
  };
  switch (mode) {
    case "app":
      return {
        ...base,
        status: `App ${app_id ?? ""}`,
        tone: "ok",
        detail:
          "Builds the repositories you installed Meridian's App on, and hears their pushes."
      };
    case "token":
      return {
        ...base,
        status: "Token",
        detail:
          "Reads repositories with a personal access token. A GitHub App limits access to the repositories you pick."
      };
    case "none":
      return {
        ...base,
        status: "Not connected",
        tone: "bad",
        detail:
          "Create a GitHub App in one click, or add a personal access token."
      };
  }
}

function cloudflare({
  connected,
  zone_name
}: Connections["cloudflare"]): Integration {
  const base = {
    icon: "traffic" as const,
    name: "Cloudflare",
    href: "/integrations/cloudflare"
  };
  return connected
    ? {
        ...base,
        status: zone_name ?? "Connected",
        tone: "ok",
        detail:
          "Serves every service on a domain in your zone, through a tunnel on each node."
      }
    : {
        ...base,
        status: "Not connected",
        tone: "bad",
        detail:
          "Add an API token to give services domains. Until then they have none."
      };
}

// Integrations: the keys Meridian uses to reach other services, each on a
// page of its own.
export function IntegrationsView() {
  const read = useQuery(queries.settings());
  if (!read.data) return <Pending queries={[read]} />;
  const { connections } = read.data;
  const integrations = [
    github(connections.github),
    cloudflare(connections.cloudflare)
  ];

  return (
    <>
      <PageHeader
        title="Integrations"
        meta="The keys Meridian reaches other services with: GitHub for source, Cloudflare for domains."
      />
      <Card className="max-w-3xl">
        <div>
          {integrations.map((item) => (
            <Row as="div" align="start" key={item.name}>
              <span className="grid size-8 shrink-0 place-items-center rounded-md border border-line bg-surface text-ink-muted">
                <Icon name={item.icon} />
              </span>
              <RowBody>
                <RowTitle>
                  <Link className="hover:underline" href={item.href}>
                    {item.name}
                  </Link>
                </RowTitle>
                <RowMeta>{item.detail}</RowMeta>
              </RowBody>
              <RowTrail className="mt-0.5">
                <Badge tone={item.tone}>{item.status}</Badge>
              </RowTrail>
            </Row>
          ))}
        </div>
        <CardFooter>
          Keys are sealed with <code>MERIDIAN_SECRETS_KEY</code> and never shown
          again.
        </CardFooter>
      </Card>
    </>
  );
}
