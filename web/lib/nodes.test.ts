import { expect, test } from "vitest"
import {
  DEPLOY_MODES,
  SERVER_ROLES,
  buildDuration,
  buildStatusWord,
  roleLabel,
  versionChoices,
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

test("each build status has its word and tone", () => {
  expect(buildStatusWord("queued")).toEqual({
    label: "Queued",
    tone: undefined,
  })
  expect(buildStatusWord("building")).toEqual({
    label: "Building",
    tone: "info",
  })
  expect(buildStatusWord("pushed")).toEqual({ label: "Built", tone: "ok" })
  expect(buildStatusWord("failed")).toEqual({ label: "Failed", tone: "bad" })
  expect(buildStatusWord("cancelled")).toEqual({
    label: "Cancelled",
    tone: undefined,
  })
})

test("a server's role reads as what it does", () => {
  expect(roleLabel("node")).toBe("Runs apps (node)")
  expect(roleLabel("build")).toBe("Builds images (build)")
  expect(roleLabel("")).toBe("None")
  expect(roleLabel("boss")).toBe("None")
  expect(SERVER_ROLES.map((r) => r.role)).toEqual(["node", "build", ""])
})

test("a build's duration runs from its start to its end, or to now", () => {
  const now = new Date("2026-12-01T12:00:00Z")
  const build = {
    started_at: "2026-12-01T11:58:55Z",
    finished_at: "2026-12-01T11:59:40Z",
  }
  expect(buildDuration(build, now)).toBe("45s")
  expect(buildDuration({ ...build, finished_at: null }, now)).toBe("1m 5s")
  expect(
    buildDuration(
      { started_at: "2026-12-01T10:00:00Z", finished_at: null },
      now,
    ),
  ).toBe("2h 0m")
  expect(buildDuration({ started_at: null, finished_at: null }, now)).toBe(null)
})

test("the deploy panel offers built tags first, then releases, once each", () => {
  const builds = [
    { tag: "c3", status: "pushed" as const },
    { tag: "b2", status: "failed" as const },
    { tag: "a1", status: "pushed" as const },
  ]
  expect(versionChoices(builds, ["v9", "a1"])).toEqual(["c3", "a1", "v9"])
})
