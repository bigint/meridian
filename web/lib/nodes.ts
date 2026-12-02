import type { components } from "@/lib/api/schema"
import type { Tone } from "@/components/ui/tone"

type UnitState = components["schemas"]["UnitStatus"]["status"]
type DeployMode = components["schemas"]["DeployMode"]
type StoredIn = components["schemas"]["SecretInfo"]["stored_in"]

// What an app's page says a server last reported for the app, and the tone
// of its badge.
const unitStates: Record<UnitState, { label: string; tone?: Tone }> = {
  applying: { label: "Deploying", tone: "info" },
  succeeded: { label: "Running", tone: "ok" },
  failed: { label: "Failed", tone: "bad" },
  waiting: { label: "Waiting for the server", tone: undefined },
}

export function unitStatus(status: UnitState) {
  return unitStates[status]
}

// Where a secret's value lives. A ci project reads GitHub's, so it says that;
// a nodes project says where the value really is, since its nodes read only
// Meridian's.
export function storedIn(where: StoredIn, mode: DeployMode): string {
  if (mode !== "nodes") return "in GitHub"
  return {
    meridian: "in Meridian, encrypted",
    github: "in GitHub (nodes can't read it)",
    none: "not set",
  }[where]
}

// What Set or Rotate asks first on a nodes project, where the nodes apply a
// new value on their next poll. A ci project asks nothing.
export function rotateWarning(
  name: string,
  mode: DeployMode,
): string | undefined {
  if (mode !== "nodes") return undefined
  return `The servers restart everything that reads ${name} within seconds, accessories included. Set it now?`
}

// The choices of a project's "Deploy with" setting.
export const DEPLOY_MODES: { mode: DeployMode; label: string }[] = [
  { mode: "ci", label: "CI (GitHub Actions)" },
  { mode: "nodes", label: "Meridian's servers" },
]

// How an app's page says who deploys it: CI's workflow, or the Kaji nodes on
// Meridian's servers.
export function deployer(mode: DeployMode) {
  const nodes = mode === "nodes"
  return {
    // Ends "... and <deploys> kaji deploy."
    deploys: nodes ? "the servers deploy it with" : "CI runs",
    redeploy: (file: string) =>
      nodes
        ? `Ask the servers to deploy the version in ${file} again? A rotated secret already applies without this.`
        : `Run the deploy workflow again for the version in ${file}? Use this after rotating a secret.`,
    result: nodes ? "The servers deploy the result." : "CI deploys the result.",
  }
}
