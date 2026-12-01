import { expect, test } from "vitest"
import { PLACES, isCurrent } from "./sidebar"

test("the Board is current on / and /board only", () => {
  expect(isCurrent("/", "/")).toBe(true)
  expect(isCurrent("/", "/board")).toBe(true)
  expect(isCurrent("/", "/apps")).toBe(false)
})

test("a place is current on its own pages, not on a path that merely starts with its name", () => {
  expect(isCurrent("/apps", "/apps/3")).toBe(true)
  expect(isCurrent("/apps", "/approvals")).toBe(false)
})

test("the places are listed in order", () => {
  expect(PLACES.map((p) => p.label)).toEqual([
    "Board",
    "Map",
    "Apps",
    "Servers",
    "Traffic",
    "Activity",
    "Projects",
    "Agents",
    "Tunnels",
    "Secrets",
    "Settings",
  ])
})
