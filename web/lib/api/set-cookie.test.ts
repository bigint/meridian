import { expect, test } from "vitest"
import { parseSetCookie, sessionCookieFrom } from "./set-cookie"

test("a session cookie with every attribute", () => {
  const c = parseSetCookie(
    "session_id=abc.def==; Path=/; Expires=Fri, 01 Jan 2100 00:00:00 GMT; HttpOnly; Secure; SameSite=Lax",
  )
  expect(c).toEqual({
    name: "session_id",
    value: "abc.def==",
    secure: true,
    expires: new Date("2100-01-01T00:00:00Z"),
    maxAge: undefined,
    expired: false,
  })
})

test("a session cookie without Secure", () => {
  const c = parseSetCookie(
    "session_id=abc; Path=/; Expires=Fri, 01 Jan 2100 00:00:00 GMT; HttpOnly; SameSite=Lax",
  )
  expect(c?.secure).toBe(false)
  expect(c?.expired).toBe(false)
})

test("a cleared cookie (Max-Age=0) is expired", () => {
  const c = parseSetCookie(
    "session_id=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
  )
  expect(c?.name).toBe("session_id")
  expect(c?.maxAge).toBe(0)
  expect(c?.expired).toBe(true)
})

test("a cookie whose Expires has passed is expired", () => {
  const c = parseSetCookie(
    "session_id=abc; Path=/; Expires=Thu, 01 Jan 1970 00:00:00 GMT; HttpOnly",
  )
  expect(c?.expired).toBe(true)
})

test("a positive Max-Age wins over a past Expires", () => {
  const c = parseSetCookie(
    "session_id=abc; Max-Age=60; Expires=Thu, 01 Jan 1970 00:00:00 GMT",
  )
  expect(c?.maxAge).toBe(60)
  expect(c?.expired).toBe(false)
})

test("another cookie is parsed under its own name", () => {
  expect(parseSetCookie("theme=dark; Path=/")?.name).toBe("theme")
})

test.each([[""], ["no-equals-sign"], ["=value; Path=/"], [";;;"]])(
  "a malformed header %j gives null",
  (header) => expect(parseSetCookie(header)).toBeNull(),
)

test("an unreadable Expires or Max-Age is ignored", () => {
  const c = parseSetCookie("session_id=abc; Expires=soon; Max-Age=later")
  expect(c?.expires).toBeUndefined()
  expect(c?.maxAge).toBeUndefined()
  expect(c?.expired).toBe(false)
})

test("sessionCookieFrom ignores other cookies and malformed headers", () => {
  expect(sessionCookieFrom(["theme=dark; Path=/", "garbage"])).toBeNull()
  expect(
    sessionCookieFrom(["theme=dark", "nonsense", "session_id=abc; Secure"]),
  ).toMatchObject({ name: "session_id", value: "abc", secure: true })
})
