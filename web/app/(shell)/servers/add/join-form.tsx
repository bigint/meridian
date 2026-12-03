"use client";

import { useMutation } from "@tanstack/react-query";
import { CodeBlock } from "@/components/code-block";
import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Check, Field } from "@/components/ui/field";
import { onSubmit, problemsOf } from "@/lib/api/action";
import { createJoinLine } from "../changes";

const roles = [
  {
    value: "node",
    name: "Node",
    detail: "Runs your services' containers."
  },
  {
    value: "builder",
    name: "Builder",
    detail: "Builds your repositories into images with Railpack."
  },
  {
    value: "control",
    name: "Control",
    detail: "Runs Meridian itself. Only the first server needs it."
  }
] as const;

// JoinForm makes a join line, shown once: it lives only in this page's
// memory, never in the query cache.
export function JoinForm() {
  const create = useMutation({ mutationFn: createJoinLine });
  const { error, errors } = problemsOf(create.error);
  return (
    <>
      {create.data && (
        <AlertBox tone="warn" title="Run this on the new server, as root">
          <p>It works once, for an hour. Meridian can&apos;t show it again.</p>
          <CodeBlock code={create.data.command} label="Join command" />
        </AlertBox>
      )}
      <form
        onSubmit={onSubmit((fields) => create.mutate(fields))}
        className="flex flex-col gap-4"
      >
        <Field label="Roles" name="roles" as="fieldset" errors={errors}>
          <div className="flex flex-col gap-2">
            {roles.map((role) => (
              <Check key={role.value}>
                <input
                  type="checkbox"
                  name="role"
                  value={role.value}
                  defaultChecked={role.value === "node"}
                />
                <span>
                  <strong>{role.name}</strong>{" "}
                  <span className="text-ink-muted">{role.detail}</span>
                </span>
              </Check>
            ))}
          </div>
        </Field>
        {error && (
          <AlertBox tone="bad">
            <p>{error}</p>
          </AlertBox>
        )}
        <div>
          <Button type="submit" variant="primary" disabled={create.isPending}>
            Make join command
          </Button>
        </div>
      </form>
    </>
  );
}
