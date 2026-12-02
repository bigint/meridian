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

// Where a secret's value lives: GitHub for a ci project, Meridian's vault for
// a nodes one.
export function storedIn(where: StoredIn): string {
  return where === "meridian" ? "in Meridian, encrypted" : "in GitHub"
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
      (nodes
        ? `Ask the servers to deploy the version in ${file} again?`
        : `Run the deploy workflow again for the version in ${file}?`) +
      " Use this after rotating a secret.",
    result: nodes ? "The servers deploy the result." : "CI deploys the result.",
  }
}
