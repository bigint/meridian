"use client";

import Link from "next/link";
import { createToken, revokeToken } from "@/app/(shell)/agents/changes";
import { CodeBlock } from "@/components/code-block";
import { ConfirmButton } from "@/components/confirm-button";
import { FieldErrors } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { AlertBox, Badge, TimeAgo } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { Check, Field } from "@/components/ui/field";
import { EmptyRow, Table } from "@/components/ui/table";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { longDate } from "@/lib/time";

type Token = components["schemas"]["AgentTokenInfo"];

// The tokens agents sign in with: make one (it is shown once, here) and
// revoke any.
export const Tokens = ({ tokens }: { tokens: Token[] }) => {
  const create = useAction({ run: createToken });
  const revoke = useAction({
    run: (id: number) => revokeToken(id),
    done: () => ({
      notice: "Revoked. Agents using it are refused from now on."
    }),
    alert: true
  });
  const { error, errors } = problemsOf(create.error);
  return (
    <Card as="section" aria-label="Agent tokens">
      <CardHeader>
        <span>Tokens</span>
        <span className="text-xs font-normal text-ink-muted">
          An agent signs in with its token. Revoke one and that agent is
          refused.
        </span>
      </CardHeader>
      <div className="flex flex-col gap-3 border-b border-line p-4">
        <form
          onSubmit={onSubmit((fields, form) =>
            create.mutate(fields, { onSuccess: () => clear(form, "label") })
          )}
          className="flex flex-wrap items-end gap-4"
        >
          <Field
            label="Label"
            name="label"
            errors={errors}
            className="w-80 max-w-full"
          >
            <input
              type="text"
              id="label"
              name="label"
              required
              placeholder="hel-1 or ci-runners"
            />
          </Field>
          <Check className="pb-1.5">
            <input type="checkbox" name="fleet" />
            <span>
              <span className="font-medium">Fleet token</span>
              <span className="block text-xs text-ink-muted">
                Any new server can join with it. Leave off to bind it to the
                first server that uses it.
              </span>
            </span>
          </Check>
          <Button
            type="submit"
            variant="primary"
            className="ms-auto"
            disabled={create.isPending}
          >
            <Icon name="plus" />
            Create token
          </Button>
        </form>
        {error && <FieldErrors errors={{ error: [error] }} name="error" />}
        {create.data && (
          <AlertBox tone="warn" title="Copy this token now">
            <p>Meridian keeps only a digest and can&apos;t show it again.</p>
            <CodeBlock code={create.data.token} label="MERIDIAN_TOKEN" />
          </AlertBox>
        )}
      </div>
      <div className="overflow-x-auto">
        <Table>
          <thead>
            <tr>
              <th scope="col">Label</th>
              <th scope="col">Server</th>
              <th scope="col">Created</th>
              <th scope="col">Last used</th>
              <th scope="col">Status</th>
              <th scope="col" className="text-end">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {tokens.map((token) => (
              <tr key={token.id}>
                <th scope="row" className="whitespace-nowrap">
                  <span
                    className={
                      token.revoked_at
                        ? "text-ink-muted line-through"
                        : "font-mono text-xs"
                    }
                  >
                    {token.label}
                  </span>
                  {token.fleet && (
                    <>
                      {" "}
                      <Badge>Fleet</Badge>
                    </>
                  )}
                </th>
                <td className="whitespace-nowrap">
                  {token.server ? (
                    <Link
                      href={`/servers/${token.server.id}`}
                      className="font-mono text-xs"
                    >
                      {token.server.name}
                    </Link>
                  ) : (
                    <span className="text-ink-faint">
                      {token.fleet
                        ? "any new server"
                        : "binds on first contact"}
                    </span>
                  )}
                </td>
                <td className="whitespace-nowrap">
                  <time dateTime={token.created_at}>
                    {longDate(new Date(token.created_at))}
                  </time>
                </td>
                <td className="whitespace-nowrap">
                  <TimeAgo time={token.last_used_at} />
                </td>
                <td>
                  {token.revoked_at ? (
                    <Badge tone="mute">
                      <Icon name="missing" />
                      Revoked
                    </Badge>
                  ) : (
                    <Badge tone="ok">
                      <Icon name="in_sync" />
                      Active
                    </Badge>
                  )}
                </td>
                <td className="text-end">
                  {!token.revoked_at && (
                    <ConfirmButton
                      message={`Revoke “${token.label}”? Agents using it stop reporting.`}
                      variant="plain-danger"
                      size="small"
                      disabled={revoke.isPending}
                      onConfirm={() => revoke.mutate(token.id)}
                    >
                      Revoke
                    </ConfirmButton>
                  )}
                </td>
              </tr>
            ))}
            {tokens.length === 0 && (
              <EmptyRow columns={6}>
                No tokens yet. Create one to connect the first server.
              </EmptyRow>
            )}
          </tbody>
        </Table>
      </div>
    </Card>
  );
};
