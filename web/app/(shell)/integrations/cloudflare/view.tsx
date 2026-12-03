"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { AutoRefresh } from "@/components/auto-refresh";
import { ConfirmButton } from "@/components/confirm-button";
import { ErrorSummary } from "@/components/form-errors";
import {
  AlertBox,
  Badge,
  PageHeader,
  TimeAgo,
  TitledSection
} from "@/components/page";
import { Pending } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Field, Fields } from "@/components/ui/field";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import type { Tone } from "@/components/ui/tone";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { connectCloudflare, disconnectCloudflare } from "../changes";

type Status = components["schemas"]["CloudflareStatus"];

const labels: Record<string, string> = { api_token: "API token", zone: "Zone" };

// Cloudflare's word for a tunnel, as a badge.
const tunnelTone: Record<string, Tone> = {
  healthy: "ok",
  degraded: "warn",
  down: "bad",
  inactive: "mute"
};

function ConnectForm({ status }: { status: Status }) {
  const save = useAction({
    run: connectCloudflare,
    done: () => ({
      notice: status.connected
        ? "Cloudflare saved."
        : "Cloudflare connected. Tunnels and records follow within a minute."
    })
  });
  const state = problemsOf(save.error);
  return (
    <form
      onSubmit={onSubmit((fields, form) =>
        // The token is never left in the form.
        save.mutate(fields, { onSettled: () => clear(form, "api_token") })
      )}
      className="flex flex-col gap-4"
    >
      {state.error && <AlertBox tone="bad">{state.error}</AlertBox>}
      <ErrorSummary errors={state.errors} labels={labels} />
      <Card>
        <CardHeader>API token and zone</CardHeader>
        <CardBody>
          <Fields>
            <Field
              label="API token"
              name="api_token"
              errors={state.errors}
              hint={
                <>
                  Make one under{" "}
                  <a
                    className="text-accent hover:underline"
                    href="https://dash.cloudflare.com/profile/api-tokens"
                    rel="noreferrer"
                    target="_blank"
                  >
                    My Profile → API Tokens
                  </a>{" "}
                  with <strong>Account · Cloudflare Tunnel · Edit</strong>,{" "}
                  <strong>Zone · DNS · Edit</strong> and{" "}
                  <strong>Zone · Zone · Read</strong>.
                  {status.connected &&
                    " Leave it blank to keep the one Meridian has."}
                </>
              }
            >
              <input
                type="password"
                name="api_token"
                id="api_token"
                autoComplete="off"
                spellCheck={false}
                placeholder={status.connected ? "Kept, sealed" : undefined}
                required={!status.connected}
              />
            </Field>
            <Field
              label="Zone"
              name="zone"
              errors={state.errors}
              hint="Services get domains under it, such as web-shop.example.com."
            >
              <input
                type="text"
                name="zone"
                id="zone"
                placeholder="example.com"
                autoComplete="off"
                spellCheck={false}
                required
                defaultValue={status.zone_name ?? ""}
              />
            </Field>
          </Fields>
        </CardBody>
      </Card>
      <div>
        <Button type="submit" variant="primary" disabled={save.isPending}>
          {status.connected ? "Save" : "Connect Cloudflare"}
        </Button>
      </div>
    </form>
  );
}

function Tunnels({ status }: { status: Status }) {
  return (
    <TitledSection title="Tunnels" count={status.tunnels.length}>
      <TableWrap>
        <Table>
          <thead>
            <tr>
              <th scope="col">Node</th>
              <th scope="col">Tunnel</th>
              <th scope="col">Status</th>
              <th scope="col">Connections</th>
              <th scope="col">Checked</th>
            </tr>
          </thead>
          <tbody>
            {status.tunnels.map((tunnel) => (
              <tr key={tunnel.name}>
                <th scope="row" className="whitespace-nowrap">
                  <Link
                    className="hover:underline"
                    href={`/servers/${tunnel.server.id}`}
                  >
                    {tunnel.server.name}
                  </Link>
                </th>
                <td className="font-mono text-xs">{tunnel.name}</td>
                <td>
                  {tunnel.tunnel_id ? (
                    <Badge tone={tunnelTone[tunnel.status ?? ""] ?? "mute"}>
                      {tunnel.status ?? "unknown"}
                    </Badge>
                  ) : (
                    <Badge tone="warn">not made yet</Badge>
                  )}
                  {tunnel.error && (
                    <p className="mt-1 text-xs text-bad">{tunnel.error}</p>
                  )}
                </td>
                <td className="tabular-nums">{tunnel.connections}</td>
                <td className="whitespace-nowrap">
                  <TimeAgo time={tunnel.checked_at} />
                </td>
              </tr>
            ))}
            {status.tunnels.length === 0 && (
              <EmptyRow columns={5}>
                No nodes yet: each node gets a tunnel when it joins.
              </EmptyRow>
            )}
          </tbody>
        </Table>
      </TableWrap>
    </TitledSection>
  );
}

function Records({ status }: { status: Status }) {
  return (
    <TitledSection title="DNS records" count={status.records.length}>
      <TableWrap>
        <Table>
          <thead>
            <tr>
              <th scope="col">Domain</th>
              <th scope="col">Service</th>
            </tr>
          </thead>
          <tbody>
            {status.records.map((record) => (
              <tr key={record.name}>
                <th scope="row" className="whitespace-nowrap">
                  <a
                    className="font-mono text-xs hover:underline"
                    href={`https://${record.name}`}
                    rel="noreferrer"
                    target="_blank"
                  >
                    {record.name}
                  </a>
                </th>
                <td className="whitespace-nowrap">
                  {record.service ? (
                    <Link
                      className="hover:underline"
                      href={`/services/${record.service.id}`}
                    >
                      {record.service.name}
                      {record.project && (
                        <span className="text-ink-muted">
                          {" "}
                          · {record.project}
                        </span>
                      )}
                    </Link>
                  ) : (
                    <span className="text-ink-faint">gone</span>
                  )}
                </td>
              </tr>
            ))}
            {status.records.length === 0 && (
              <EmptyRow columns={2}>
                No records yet: a service gets one once it is deployed.
              </EmptyRow>
            )}
          </tbody>
        </Table>
      </TableWrap>
    </TitledSection>
  );
}

// Cloudflare: the token and zone, each node's tunnel, and the records
// Meridian keeps for the services' domains.
export function CloudflareView() {
  const read = useQuery(queries.cloudflare());
  const disconnect = useAction({
    run: disconnectCloudflare,
    alert: true,
    done: (left) => ({
      notice:
        left.length === 0
          ? "Cloudflare disconnected."
          : `Cloudflare disconnected. Delete these in Cloudflare yourself: ${left.join("; ")}.`
    })
  });
  if (!read.data) return <Pending queries={[read]} />;
  const status = read.data;

  return (
    <>
      <AutoRefresh />
      <PageHeader
        title="Cloudflare"
        meta="Each node runs a Cloudflare Tunnel beside Torii, and each service's domain points at its node's tunnel. Cloudflare serves HTTPS; nodes need no open ports."
      />
      <div className="flex max-w-4xl flex-col gap-6">
        {status.can_connect ? (
          <ConnectForm status={status} />
        ) : (
          <AlertBox tone="warn" title="Set MERIDIAN_SECRETS_KEY first">
            Meridian keeps the API token sealed with it.
          </AlertBox>
        )}

        {status.connected && (
          <>
            {status.problems.length > 0 && (
              <AlertBox tone="bad" title="Cloudflare isn't fully in step">
                <ul className="list-disc pl-4">
                  {status.problems.map((problem) => (
                    <li key={problem}>{problem}</li>
                  ))}
                </ul>
              </AlertBox>
            )}
            <p className="text-xs text-ink-muted">
              Meridian checks Cloudflare every 30 seconds and after every
              deploy. Last checked <TimeAgo time={status.checked_at} />.
            </p>
            <Tunnels status={status} />
            <Records status={status} />
            <TitledSection title="Disconnect">
              <div>
                <ConfirmButton
                  message="Disconnect Cloudflare? Meridian deletes the tunnels and DNS records it made, and services lose their domains."
                  variant="plain-danger"
                  size="small"
                  disabled={disconnect.isPending}
                  onConfirm={() => disconnect.mutate()}
                >
                  Disconnect Cloudflare
                </ConfirmButton>
              </div>
            </TitledSection>
          </>
        )}
      </div>
    </>
  );
}
