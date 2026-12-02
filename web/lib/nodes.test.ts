import { expect, test } from "vitest"
import { DEPLOY_MODES, deployer, storedIn, unitStatus } from "./nodes"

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

test("a nodes app says the servers deploy it, a ci app says CI does", () => {
  const ci = deployer("ci")
  expect(ci.deploys).toBe("CI runs")
  expect(ci.redeploy("deploy/web.version")).toBe(
    "Run the deploy workflow again for the version in deploy/web.version? Use this after rotating a secret.",
  )
  expect(ci.result).toBe("CI deploys the result.")

  const nodes = deployer("nodes")
  expect(nodes.deploys).toBe("the servers deploy it with")
  expect(nodes.redeploy("deploy/web.version")).toBe(
    "Ask the servers to deploy the version in deploy/web.version again? Use this after rotating a secret.",
  )
  expect(nodes.result).toBe("The servers deploy the result.")
})
