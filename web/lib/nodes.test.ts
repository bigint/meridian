import { expect, test } from "vitest"
import {
  DEPLOY_MODES,
  deployer,
  rotateWarning,
  storedIn,
  unitStatus,
} from "./nodes"

test("each unit status has its words and tone", () => {
  expect(unitStatus("applying")).toEqual({ label: "Deploying", tone: "info" })
  expect(unitStatus("succeeded")).toEqual({ label: "Running", tone: "ok" })
  expect(unitStatus("failed")).toEqual({ label: "Failed", tone: "bad" })
  expect(unitStatus("waiting")).toEqual({
    label: "Waiting for the server",
    tone: undefined,
  })
})

test("a nodes project's secret says where its value lives", () => {
  expect(storedIn("meridian", "nodes")).toBe("in Meridian, encrypted")
  expect(storedIn("github", "nodes")).toBe("in GitHub (nodes can't read it)")
  expect(storedIn("none", "nodes")).toBe("not set")
})

test("a ci project's secret is in GitHub, as CI reads it", () => {
  expect(storedIn("github", "ci")).toBe("in GitHub")
  expect(storedIn("none", "ci")).toBe("in GitHub")
  expect(storedIn("meridian", "ci")).toBe("in GitHub")
})

test("setting a secret on a nodes project warns that it applies at once", () => {
  expect(rotateWarning("DATABASE_URL", "nodes")).toBe(
    "The servers restart everything that reads DATABASE_URL within seconds, accessories included. Set it now?",
  )
  expect(rotateWarning("DATABASE_URL", "ci")).toBeUndefined()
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
    "Ask the servers to deploy the version in deploy/web.version again? A rotated secret already applies without this.",
  )
  expect(nodes.result).toBe("The servers deploy the result.")
})
