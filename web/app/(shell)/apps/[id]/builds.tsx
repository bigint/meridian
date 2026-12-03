import Link from "next/link"
import { ConfirmButton } from "@/components/confirm-button"
import { Badge, TimeAgo, TitledSection } from "@/components/page"
import { EmptyRow, Table, TableWrap } from "@/components/ui/table"
import type { components } from "@/lib/api/schema"
import { buildDuration, buildStatusWord } from "@/lib/nodes"
import { cancelBuild, rebuildBuild, setBuildSettings } from "../actions"
import { BuildSwitch } from "./build-switch"

type AppDetail = components["schemas"]["AppDetail"]
type Build = components["schemas"]["BuildInfo"]

function BuildStatus({ build }: { build: Build }) {
  const { label, tone } = buildStatusWord(build.status)
  return (
    <>
      <Badge tone={tone}>{label}</Badge>
      {/* Why it failed, or why a queued build waits. */}
      {build.error &&
        (build.status === "failed" || build.status === "queued") && (
          <p
            className={
              build.status === "failed"
                ? "mt-1 text-xs wrap-anywhere text-bad"
                : "mt-1 text-xs wrap-anywhere text-ink-muted"
            }
          >
            {build.error}
          </p>
        )}
    </>
  )
}

// The app's image builds in a project its servers deploy: the Build on push
// and Deploy on push switches, and the newest builds.
export function Builds({ app }: { app: AppDetail }) {
  if (app.deploy_mode !== "nodes") return null
  const now = new Date()
  return (
    <TitledSection title="Builds" count={app.builds.length}>
      <div className="flex flex-wrap items-center gap-4">
        <BuildSwitch
          action={setBuildSettings.bind(null, app.id, "build_on_push")}
          name="build_on_push"
          label="Build on push"
          on={app.build_on_push}
        />
        <BuildSwitch
          action={setBuildSettings.bind(null, app.id, "deploy_on_push")}
          name="deploy_on_push"
          label="Deploy on push"
          on={app.deploy_on_push}
        >
          {app.deploy_paused_by_rollback && (
            <Badge tone="warn">Paused by a roll back</Badge>
          )}
        </BuildSwitch>
      </div>
      <TableWrap>
        <Table>
          <thead>
            <tr>
              <th scope="col">Commit</th>
              <th scope="col">Status</th>
              <th scope="col">Duration</th>
              <th scope="col">Queued</th>
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {app.builds.map((build) => (
              <tr key={build.id} data-build="">
                <td>
                  <a
                    href={build.url}
                    className="font-mono text-xs text-accent hover:underline"
                    data-tooltip={build.tag}
                  >
                    {build.commit_sha.slice(0, 7)}
                  </a>
                </td>
                <td>
                  <BuildStatus build={build} />
                </td>
                <td className="whitespace-nowrap">
                  {buildDuration(build, now) ?? (
                    <span className="text-ink-faint">–</span>
                  )}
                </td>
                <td className="whitespace-nowrap">
                  <TimeAgo time={build.created_at} />
                </td>
                <td className="whitespace-nowrap">
                  {build.started_at && (
                    <Link
                      href={`/builds/${build.id}/log?app=${app.id}`}
                      prefetch={false}
                      className="text-xs text-accent hover:underline"
                    >
                      Log
                    </Link>
                  )}
                  {(build.status === "building" ||
                    build.status === "queued") && (
                    <form
                      action={cancelBuild.bind(null, app.id, build.id)}
                      className="ml-2 inline"
                    >
                      <ConfirmButton
                        variant="danger"
                        size="small"
                        message={`Cancel the build of ${build.commit_sha.slice(0, 7)}?`}
                      >
                        Cancel
                      </ConfirmButton>
                    </form>
                  )}
                  {(build.status === "failed" ||
                    build.status === "cancelled") && (
                    <form
                      action={rebuildBuild.bind(null, app.id, build.id)}
                      className="ml-2 inline"
                    >
                      <ConfirmButton
                        size="small"
                        message={`Build ${build.commit_sha.slice(0, 7)} again?`}
                      >
                        Rebuild
                      </ConfirmButton>
                    </form>
                  )}
                </td>
              </tr>
            ))}
            {app.builds.length === 0 && (
              <EmptyRow columns={5}>
                No builds yet.{" "}
                {app.build_on_push
                  ? "The next push to the source repo builds one."
                  : "Turn on Build on push to build every push."}
              </EmptyRow>
            )}
          </tbody>
        </Table>
      </TableWrap>
    </TitledSection>
  )
}
