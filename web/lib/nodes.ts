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
