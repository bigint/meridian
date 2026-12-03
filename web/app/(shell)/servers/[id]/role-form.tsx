"use client"

import { useActionState, useState } from "react"
import type { FormState } from "@/lib/api/action"
import { SERVER_ROLES } from "@/lib/nodes"
import { setServerRole } from "../actions"
import { CodeBlock } from "@/components/code-block"
import { AlertBox } from "@/components/page"
import { Button } from "@/components/ui/button"
import { Field, Fields } from "@/components/ui/field"

const initial: FormState = {}

// Meridian's public build key, or why it has none.
export type BuildKey = { publicKey: string } | { error: string }

// The server's role and, for the build server, the SSH settings Meridian
// reaches it with and the key to let Meridian in.
export function RoleForm({
  id,
  role,
  sshAddress,
  sshUser,
  sshPort,
  buildKey,
}: {
  id: number
  role: string
  sshAddress: string | null
  sshUser: string | null
  sshPort: number | null
  // Null until the server's saved role is build.
  buildKey: BuildKey | null
}) {
  const [state, action, pending] = useActionState(
    setServerRole.bind(null, id),
    initial,
  )
  const [chosen, setChosen] = useState(state.values?.role ?? role)
  const value = (name: string, saved: string) => state.values?.[name] ?? saved
  return (
    <form action={action}>
      <Fields>
        <Field label="Role" name="role" errors={state.errors}>
          <select
            id="role"
            name="role"
            value={chosen}
            onChange={(event) => setChosen(event.target.value)}
          >
            {SERVER_ROLES.map((r) => (
              <option key={r.role} value={r.role}>
                {r.label}
              </option>
            ))}
          </select>
        </Field>
        {chosen === "build" && (
          <>
            <Field label="SSH address" name="ssh_address" errors={state.errors}>
              <input
                type="text"
                id="ssh_address"
                name="ssh_address"
                autoComplete="off"
                placeholder="10.0.0.5"
                defaultValue={value("ssh_address", sshAddress ?? "")}
                className="font-mono"
              />
            </Field>
            <Fields layout="row">
              <Field label="User" name="ssh_user" errors={state.errors}>
                <input
                  type="text"
                  id="ssh_user"
                  name="ssh_user"
                  autoComplete="off"
                  defaultValue={value("ssh_user", sshUser ?? "root")}
                  className="font-mono"
                />
              </Field>
              <Field label="Port" name="ssh_port" errors={state.errors}>
                <input
                  type="number"
                  id="ssh_port"
                  name="ssh_port"
                  min={1}
                  max={65535}
                  defaultValue={value("ssh_port", String(sshPort ?? 22))}
                />
              </Field>
            </Fields>
            {buildKey === null ? (
              <p className="text-xs text-ink-muted">
                Save the role to see Meridian&apos;s key.
              </p>
            ) : "publicKey" in buildKey ? (
              <div className="flex flex-col gap-2" data-build-key="">
                <p className="text-xs text-ink-muted">
                  Add this to the build server&apos;s{" "}
                  <code>~/.ssh/authorized_keys</code>.
                </p>
                <CodeBlock code={buildKey.publicKey} label="Public key" />
              </div>
            ) : (
              <AlertBox tone="warn" title="Meridian has no build key yet">
                <p>{buildKey.error}</p>
              </AlertBox>
            )}
          </>
        )}
        <div>
          <Button type="submit" disabled={pending}>
            Save role
          </Button>
        </div>
        {state.error && <p className="text-xs text-bad">{state.error}</p>}
      </Fields>
    </form>
  )
}
