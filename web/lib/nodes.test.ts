import { expect, test } from "vitest"
import { DEPLOY_MODES, storedIn, unitStatus } from "./nodes"

test("each unit status has its words and tone", () => {
  expect(unitStatus("applying")).toEqual({ label: "Deploying", tone: "info" })
  expect(unitStatus("succeeded")).toEqual({ label: "Running", tone: "ok" })
  expect(unitStatus("failed")).toEqual({ label: "Failed", tone: "bad" })
  expect(unitStatus("waiting")).toEqual({
    label: "Waiting for the server",
    tone: undefined,
  })
})

test("a secret says where its value lives", () => {
  expect(storedIn("github")).toBe("in GitHub")
  expect(storedIn("meridian")).toBe("in Meridian, encrypted")
})

test("a project deploys with CI or Meridian's servers", () => {
  expect(DEPLOY_MODES).toEqual([
    { mode: "ci", label: "CI (GitHub Actions)" },
    { mode: "nodes", label: "Meridian's servers" },
  ])
})
