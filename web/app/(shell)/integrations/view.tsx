"use client";

import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { ConfirmButton } from "@/components/confirm-button";
import { FieldErrors } from "@/components/form-errors";
import { AlertBox, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { Table, TableWrap } from "@/components/ui/table";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { deleteIntegration, setIntegration } from "./changes";

type Integration = components["schemas"]["Integration"];

// What an empty value looks like, by key.
const examples: Record<string, string> = {
  GITHUB_PAT: "github_pat_…",
  CLOUDFLARE_API_TOKEN: "Cloudflare API token",
  CLOUDFLARE_ZONE: "example.com"
};

// What removing a key does, by key.
const removing: Record<string, string> = {
  GITHUB_PAT:
    "Remove GITHUB_PAT? Meridian can't read repositories until it is set again.",
  CLOUDFLARE_API_TOKEN:
    "Remove CLOUDFLARE_API_TOKEN? Meridian deletes the tunnel and DNS records it made, and services lose their domains."
};

const toneText = { ok: "text-ok", warn: "text-warn", bad: "text-bad" };

function placeholder(it: Integration): string {
  if (it.from === "environment") return "Set in the environment";
  if (it.set && it.secret) return "Set · enter a new one to replace it";
  return examples[it.key] ?? "";
}

function KeyRow({ it, canKeep }: { it: Integration; canKeep: boolean }) {
  const save = useAction({
    run: (form: FormData) => setIntegration(it.key, form),
    done: () => ({ notice: `${it.key} saved.` })
  });
  const remove = useAction({
    run: () => deleteIntegration(it.key),
    alert: true,
    done: (left) => ({
      notice:
        left.length === 0
          ? `${it.key} removed.`
          : `${it.key} removed. Delete these in Cloudflare yourself: ${left.join("; ")}.`
    })
  });
  const state = problemsOf(save.error);
  const id = `value-${it.key}`;
  return (
    <tr>
      <th scope="row" className="w-1/3 align-top">
        <label htmlFor={id} className="font-mono text-xs">
          {it.key}
        </label>
        {it.status && (
          <p
            className={cx(
              "mt-1 text-xs font-normal",
              it.tone ? toneText[it.tone] : "text-ink-muted"
            )}
          >
            {it.status}
          </p>
        )}
        {it.problems.map((problem) => (
          <p key={problem} className="mt-1 text-xs font-normal text-bad">
            {problem}
          </p>
        ))}
      </th>
      <td className="align-top">
        <form
          onSubmit={onSubmit((fields, form) =>
            // A secret is never left in the form.
            save.mutate(fields, {
              onSettled: () => it.secret && clear(form, "value")
            })
          )}
          className="flex flex-col gap-1"
        >
          <div className="flex gap-2">
            <input
              type={it.secret ? "password" : "text"}
              name="value"
              id={id}
              className="font-mono"
              autoComplete="off"
              spellCheck={false}
              placeholder={placeholder(it)}
              defaultValue={it.secret ? undefined : (it.value ?? "")}
              disabled={!canKeep}
              required
            />
            <Button type="submit" disabled={!canKeep || save.isPending}>
              Save
            </Button>
          </div>
          {state.error && <p className="text-xs text-bad">{state.error}</p>}
          <FieldErrors errors={state.errors} name="value" />
        </form>
      </td>
      <td className="w-px whitespace-nowrap text-end align-top">
        {it.removable && (
          <ConfirmButton
            message={removing[it.key] ?? `Remove ${it.key}?`}
            variant="plain-danger"
            size="small"
            disabled={remove.isPending}
            onConfirm={() => remove.mutate()}
          >
            Remove
          </ConfirmButton>
        )}
      </td>
    </tr>
  );
}

// Integrations: the keys Meridian reaches other services with, one per row.
export function IntegrationsView() {
  const read = useQuery(queries.integrations());
  if (!read.data) return <Pending queries={[read]} />;
  const { keys, can_keep } = read.data;

  return (
    <>
      <AutoRefresh />
      <PageHeader
        title="Integrations"
        meta="The keys Meridian reaches other services with: GitHub for source, Cloudflare for domains."
      />
      <div className="flex max-w-4xl flex-col gap-4">
        {!can_keep && (
          <AlertBox tone="warn" title="Set MERIDIAN_SECRETS_KEY first">
            Meridian keeps these keys sealed with it.
          </AlertBox>
        )}
        <TableWrap>
          <Table className="w-full">
            <thead>
              <tr>
                <th scope="col">Key</th>
                <th scope="col">Value</th>
                <th scope="col" className="text-end">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {keys.map((it) => (
                <KeyRow key={it.key} it={it} canKeep={can_keep} />
              ))}
            </tbody>
          </Table>
        </TableWrap>
      </div>
    </>
  );
}
