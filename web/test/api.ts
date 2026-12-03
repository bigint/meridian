import { problemsOf } from "@/lib/api/action"

// Helpers for tests of the changes pages make through the API. A test file
// stands in for the client with:
//
//   const api = vi.hoisted(() => ({ GET: vi.fn(), POST: vi.fn(), ... }))
//   vi.mock("@/lib/api/client", async (original) => ({
//     ...(await original<typeof import("@/lib/api/client")>()),
//     api,
//   }))

// answer is what openapi-fetch hands back for a status and a body: data on
// success, error otherwise.
export function answer(status: number, body?: unknown) {
  const ok = status >= 200 && status < 300
  return ok
    ? { data: body, response: { status, ok } }
    : { error: body, response: { status, ok } }
}

// problems is what a form shows once call fails: nothing when it worked.
export async function problems(call: Promise<unknown>) {
  return problemsOf(
    await call.then(
      () => undefined,
      (error: unknown) => error,
    ),
  )
}

// form is a submitted form's fields; an array is a field sent repeatedly.
export function form(fields: Record<string, string | string[]>): FormData {
  const data = new FormData()
  for (const [name, value] of Object.entries(fields)) {
    for (const v of Array.isArray(value) ? value : [value]) data.append(name, v)
  }
  return data
}
