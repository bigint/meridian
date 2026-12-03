import { expect, test } from "vitest"
import { longDate, longTime, timeAgoInWords } from "./time"

const start = new Date("2026-12-01T08:00:00Z")

test.each([
  [0, "less than a minute"],
  [29, "less than a minute"],
  [30, "1 minute"],
  [89, "1 minute"],
  [90, "2 minutes"],
  [2669, "44 minutes"],
  [2670, "about 1 hour"],
  [5369, "about 1 hour"],
  [5370, "about 2 hours"],
  [86369, "about 24 hours"],
  [86370, "1 day"],
  [151169, "1 day"],
  [151170, "2 days"],
  [2591969, "30 days"],
  [2592000, "about 1 month"],
  [3887970, "about 2 months"],
  [5183970, "2 months"],
  [17280000, "7 months"],
  [31536000, "about 1 year"],
  [40176000, "over 1 year"],
  [57456000, "almost 2 years"],
])("%i seconds is %s", (seconds, words) => {
  const to = new Date(start.getTime() + seconds * 1000)
  expect(timeAgoInWords(start, to)).toBe(words)
  expect(timeAgoInWords(to, start)).toBe(words)
})

test("longTime is the date and the UTC time", () => {
  expect(longTime(new Date("2026-12-01T08:37:33Z"))).toBe(
    "December 01, 2026 08:37",
  )
})

test("longDate is the day, in UTC", () => {
  expect(longDate(new Date("2026-12-01T23:30:00Z"))).toBe("December 1, 2026")
})
