"use client";

import { CodeBlock } from "@/components/code-block";
import { FieldErrors } from "@/components/form-errors";
import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Check, Field } from "@/components/ui/field";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { createToken } from "./changes";

// TokenForm makes an agent token and shows it once, above the form: it
// lives only in this page's memory, never in the query cache.
export function TokenForm() {
  const create = useAction({ run: createToken });
  const { error, errors } = problemsOf(create.error);
  return (
    <>
      {create.data && (
        <AlertBox tone="warn" title="Copy this token now">
          <p>Meridian keeps only a digest and can&apos;t show it again.</p>
          <CodeBlock code={create.data.token} label="MERIDIAN_TOKEN" />
        </AlertBox>
      )}
      <form
        onSubmit={onSubmit((fields, form) =>
          create.mutate(fields, { onSuccess: () => clear(form, "label") })
        )}
        className="flex flex-col gap-3"
      >
        <Field label="Label" name="label" errors={errors}>
          <input
            type="text"
            id="label"
            name="label"
            required
            placeholder="web-1"
          />
        </Field>
        <Check>
          <input type="checkbox" name="fleet" />
          <span>
            Fleet token, shared by many servers{" "}
            <span className="block text-xs text-ink-muted">
              Meridian tells the servers apart by machine ID. One token per
              server is safer, because revoking it stops only that server.
            </span>
          </span>
        </Check>
        {error && <FieldErrors errors={{ error: [error] }} name="error" />}
        <div>
          <Button type="submit" variant="primary" disabled={create.isPending}>
            Create token
          </Button>
        </div>
      </form>
    </>
  );
}
