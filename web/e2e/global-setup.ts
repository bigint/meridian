import { execFileSync } from "node:child_process"
import { join } from "node:path"

// Reads the setup code the e2e server prints for its secret, so the specs can
// complete first run.
export default function globalSetup() {
  const binary = join(import.meta.dirname, ".tmp", "meridian")
  const output = execFileSync(binary, ["setup-code"], {
    env: { ...process.env, SECRET_KEY_BASE: "e2e-secret" },
    encoding: "utf8",
  })
  process.env.E2E_SETUP_CODE = output.trim()
}
