"use server"

import { attempt, bodyOf, signInAgain, tryAgain } from "@/lib/api/action"
import { api } from "@/lib/api/server"
import type { components } from "@/lib/api/schema"

export type ConnectorState = {
  problems?: string[]
  error?: string
  proposed?: components["schemas"]["ConnectorProposed"]
}

// proposeConnectors proposes the change the page previewed.
export async function proposeConnectors(
  project: number,
  secret: string,
  hosts: string[],
  prev: ConnectorState,
): Promise<ConnectorState> {
  // A second press after it went through proposes nothing again.
  if (prev.proposed) return prev
  const path = `/tunnels/connectors?project=${project}&secret=${encodeURIComponent(secret)}`
  const result = await attempt(async () =>
    (await api()).POST("/api/tunnels/connectors", {
      body: { project, secret, hosts },
    }),
  )
  const status = result?.response.status
  if (status === 401) signInAgain(path)
  if (status === 201 && result?.data) return { proposed: result.data }
  const body = bodyOf(result?.error)
  const errors = body?.errors as Record<string, string[]> | undefined
  if (status === 422 && errors?.base) return { problems: errors.base }
  return { error: typeof body?.error === "string" ? body.error : tryAgain }
}
