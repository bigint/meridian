import { AlertBox } from "@/components/page"
import type { components } from "@/lib/api/schema"
import { pluralize, toSentence } from "@/lib/text"
import { staged } from "@/lib/staged"
import { longDate } from "@/lib/time"
import { Button } from "@/components/ui/button"
import { applyChanges, discardDraft, resumeAutoDeploy } from "../actions"

type Service = components["schemas"]["ServiceDetail"]
type Deployment = components["schemas"]["Deployment"]

// What waits to deploy: the staged settings and changed variables, with
// Deploy and Discard. And, after a rollback, that pushes don't deploy.
export function PendingBanner({
  service,
  deployments,
}: {
  service: Service
  deployments: Deployment[]
}) {
  const names = staged(service.settings, service.draft)
  const variables = service.pending_changes > names.length
  const what = variables ? [...names, "variables"] : names
  const rollback = deployments.find((d) => d.kind === "rollback")
  return (
    <>
      {service.pending_changes > 0 && (
        <AlertBox
          tone="warn"
          title={pluralize(service.pending_changes, "change")}
        >
          <p>
            Staged: {toSentence(what)}. Nothing changes until you deploy them.
          </p>
          <div className="mt-1 flex gap-2">
            <form action={applyChanges.bind(null, service.id)}>
              <Button type="submit" variant="primary" size="small">
                Deploy
              </Button>
            </form>
            {service.draft && (
              <form action={discardDraft.bind(null, service.id)}>
                <Button type="submit" size="small">
                  Discard
                </Button>
              </form>
            )}
          </div>
        </AlertBox>
      )}
      {service.auto_deploy_paused && (
        <AlertBox>
          <p>
            {rollback
              ? `Auto-deploy is off since the rollback on ${longDate(new Date(rollback.created_at))}.`
              : "Auto-deploy is off since a rollback."}{" "}
            Pushes to the branch don&apos;t deploy until you turn it back on.
          </p>
          <form action={resumeAutoDeploy.bind(null, service.id)}>
            <Button type="submit" size="small">
              Turn back on
            </Button>
          </form>
        </AlertBox>
      )}
    </>
  )
}
