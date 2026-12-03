"use client";

import { FieldErrors } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { Table, TableWrap } from "@/components/ui/table";
import { clear, onSubmit, problemsOf } from "@/lib/api/action";
import {
  examples,
  type Integration,
  inputId,
  look,
  sourceName,
  useSaveKey,
  what
} from "./keys";

function placeholder(it: Integration): string {
  if (it.from === "environment") return "Set in the environment";
  if (it.set && it.secret) return "Set · enter a new one to replace it";
  return examples[it.key] ?? "";
}

function KeyRow({ it, canKeep }: { it: Integration; canKeep: boolean }) {
  const save = useSaveKey(it);
  const state = problemsOf(save.error);
  const id = inputId(it.key);
  const locked = !canKeep || it.from === "environment";
  const { tone, icon } = look(it);
  return (
    <tr>
      <th scope="row" className="align-top">
        <label htmlFor={id} className="font-mono text-[13px]">
          {it.key}
        </label>
        <p className="text-xs font-normal text-ink-muted">
          {what[it.key] ?? ""}
        </p>
      </th>
      <td className="align-top">
        {it.from ? <Badge>{sourceName(it.from)}</Badge> : null}
      </td>
      <td className="align-top">
        <Badge tone={tone}>
          <Icon name={icon} />
          {it.status ?? (it.set ? "Set" : "Not set")}
        </Badge>
      </td>
      <td className="min-w-72 align-top">
        <form
          id={`form-${it.key}`}
          onSubmit={onSubmit((fields, form) =>
            // A secret is never left in the form.
            save.mutate(fields, {
              onSettled: () => it.secret && clear(form, "value")
            })
          )}
          className="flex flex-col gap-1"
        >
          <input
            type={it.secret ? "password" : "text"}
            name="value"
            id={id}
            className="font-mono"
            autoComplete="off"
            spellCheck={false}
            placeholder={placeholder(it)}
            defaultValue={it.secret ? undefined : (it.value ?? "")}
            disabled={locked}
            required
          />
          {state.error && <p className="text-xs text-bad">{state.error}</p>}
          <FieldErrors errors={state.errors} name="value" />
        </form>
      </td>
      <td className="align-top text-end">
        <Button
          type="submit"
          form={`form-${it.key}`}
          size="small"
          disabled={locked || save.isPending}
        >
          Save
        </Button>
      </td>
    </tr>
  );
}

// The keys, one per row: where each comes from, how it is doing, and a field
// to set it.
export function KeysTable({
  keys,
  canKeep
}: {
  keys: Integration[];
  canKeep: boolean;
}) {
  return (
    <Card as="section" aria-label="Keys">
      <CardHeader>
        <span>
          Keys{" "}
          <span className="text-xs font-normal text-ink-muted">· advanced</span>
        </span>
        <span className="text-xs font-normal text-ink-muted">
          Stored keys are encrypted with MERIDIAN_SECRETS_KEY. Keys from the
          environment win and can&apos;t be edited here.
        </span>
      </CardHeader>
      <TableWrap>
        <Table className="w-full">
          <thead>
            <tr>
              <th scope="col">Key</th>
              <th scope="col">Source</th>
              <th scope="col">Status</th>
              <th scope="col">Value</th>
              <th scope="col">
                <span className="sr-only">Action</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {keys.map((it) => (
              <KeyRow key={it.key} it={it} canKeep={canKeep} />
            ))}
          </tbody>
        </Table>
      </TableWrap>
    </Card>
  );
}
