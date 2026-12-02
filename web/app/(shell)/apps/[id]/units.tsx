import Link from "next/link"
import { shortVersion } from "@/components/fleet"
import { AlertBox, Badge, TimeAgo, TitledSection } from "@/components/page"
import { Row, RowBody, RowTitle, RowTrail, Rows } from "@/components/ui/row"
import type { components } from "@/lib/api/schema"
import { unitStatus } from "@/lib/nodes"

type AppDetail = components["schemas"]["AppDetail"]

// What each server Meridian deploys the app to last said, in a project that
// deploys with Meridian's servers, and why some server can't run it now.
export function Units({ app }: { app: AppDetail }) {
  if (app.units.length === 0 && app.problems.length === 0) return null
  return (
    <TitledSection title="Deploys on each server" count={app.units.length}>
      {app.problems.length > 0 && (
        <AlertBox tone="warn" title="Some servers can't run this app">
          <ul data-unit-problems="">
            {app.problems.map((problem) => (
              <li key={problem}>{problem}</li>
            ))}
          </ul>
        </AlertBox>
      )}
      {app.units.length > 0 && (
        <Rows>
          {app.units.map((unit) => {
            const { label, tone } = unitStatus(unit.status)
            return (
              <Row key={unit.server_id} align="start" data-unit="">
                <RowBody>
                  <RowTitle>
                    <Link
                      href={`/servers/${unit.server_id}`}
                      className="font-mono text-xs"
                    >
                      {unit.server}
                    </Link>
                  </RowTitle>
                  {unit.status === "failed" && unit.error && (
                    <pre className="mt-2 overflow-x-auto rounded-md border border-line bg-surface px-3 py-2 font-mono text-xs wrap-anywhere whitespace-pre-wrap text-bad">
                      {unit.error}
                    </pre>
                  )}
                </RowBody>
                <RowTrail>
                  {unit.version && (
                    <code data-tooltip={unit.version}>
                      {shortVersion(unit.version)}
                    </code>
                  )}
                  <Badge tone={tone}>{label}</Badge>
                  {unit.reported_at && <TimeAgo time={unit.reported_at} />}
                </RowTrail>
              </Row>
            )
          })}
        </Rows>
      )}
    </TitledSection>
  )
}
