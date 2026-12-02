import Link from "next/link"
import { cx } from "@/lib/cx"
import { AutoRefresh } from "@/components/auto-refresh"
import { Fragment } from "react"
import {
  Attention,
  Disclosure,
  Matrix,
  Pagination,
  StateBadge,
  StateChips,
} from "@/components/board"
import { Icon } from "@/components/icon"
import { EmptyState, PageHeader } from "@/components/page"
import type { components } from "@/lib/api/schema"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { MEANINGS, STATES, param, pathWith } from "@/lib/drift"
import { pluralize } from "@/lib/text"
import { Button, ButtonLink } from "@/components/ui/button"
import { Field, Filters } from "@/components/ui/field"
import { Segmented, segmentClass } from "@/components/ui/segmented"
import { Facts } from "@/components/ui/facts"

type BoardPage = components["schemas"]["BoardPage"]
type Search = Record<string, string | string[] | undefined>

const KEYS = [
  "project",
  "app",
  "state",
  "group",
  "view",
  "page",
  "region",
  "provider",
  "role",
] as const
const LABEL_KEYS = ["region", "provider", "role"] as const

// The board: what needs attention, then every app on every server.
export async function BoardView({
  path,
  searchParams,
}: {
  path: string
  searchParams: Promise<Search>
}) {
  const raw = await searchParams
  const query: Record<string, string | undefined> = {}
  for (const key of KEYS) query[key] = param(raw[key])
  const page = Number.parseInt(query.page ?? "", 10)
  const project = Number.parseInt(query.project ?? "", 10)

  const board: BoardPage = pageData(
    await (
      await api()
    ).GET("/api/board", {
      params: {
        query: {
          project:
            Number.isSafeInteger(project) && project > 0 ? project : undefined,
          app: query.app,
          state: query.state,
          group: query.group,
          view: query.view,
          page: Number.isSafeInteger(page) ? page : undefined,
          region: query.region,
          provider: query.provider,
          role: query.role,
        },
      },
    }),
    path,
  )

  const at = (changes: Record<string, string | number | undefined>) =>
    pathWith(path, query, changes, "everything")
  const allMatch =
    Object.entries(board.summary).every(
      ([state, n]) => state === "in_sync" || n === 0,
    ) && (board.summary.in_sync ?? 0) > 0
  const verdict = allMatch ? "all matching Git" : "compared with Git"
  const filtered = Object.keys(board.filters).filter(
    (k) => k !== "view" && k !== "state",
  )
  const steps = [
    {
      title: "Connect your infra repository",
      detail: "Meridian reads your Kamal configs from it.",
      href: "/projects/new",
      done: board.getting_started.projects,
    },
    {
      title: "Put the agent on your servers",
      detail:
        "Then the board compares what each server runs with what Git says.",
      href: "/agents",
      done: board.getting_started.reports,
    },
    {
      title: "Deploy something",
      detail:
        "Pick an app, type a version and press Deploy. Meridian commits it, and CI runs kamal deploy.",
      href: "/apps",
      done: board.getting_started.deploys,
    },
  ]

  return (
    <div className="page--wide stack-l">
      <AutoRefresh />
      <PageHeader
        title="Board"
        meta={`${pluralize(board.apps.length, "app")} on ${pluralize(board.servers.length, "server")}, ${verdict}`}
      >
        <ButtonLink href="/apps/new" variant="primary">
          <Icon name="plus" /> New app
        </ButtonLink>
      </PageHeader>

      {!steps.every((s) => s.done) && (
        <section className="section" aria-labelledby="section-getting-started">
          <div className="section__header">
            <h2 id="section-getting-started" className="section__title">
              Getting started
            </h2>
          </div>
          <ol className="grid gap-2 sm:grid-cols-3">
            {steps.map((step, i) => (
              <li
                key={step.title}
                className={cx(
                  "flex gap-3 rounded-lg border p-3",
                  step.done ? "border-line bg-surface" : "border-accent/40",
                )}
              >
                <span
                  className={cx(
                    "grid size-6 shrink-0 place-items-center rounded-full text-xs font-semibold",
                    step.done
                      ? "bg-ok-soft text-ok"
                      : "bg-accent text-accent-ink",
                  )}
                >
                  {step.done ? "✓" : i + 1}
                </span>
                <div>
                  {step.done ? (
                    <span className="font-medium text-ink-muted line-through">
                      {step.title}
                    </span>
                  ) : (
                    <Link href={step.href} className="font-medium text-ink">
                      {step.title}
                    </Link>
                  )}
                  <p className="mt-0.5 text-xs text-ink-muted">{step.detail}</p>
                </div>
              </li>
            ))}
          </ol>
        </section>
      )}

      <Attention board={board} projects={board.projects} />

      <section className="section" aria-labelledby="everything">
        <div className="section__header">
          <h2 id="everything" className="section__title">
            Every app on every server
          </h2>
          <Segmented as="nav" aria-label="Arrange the grid">
            <Link
              className={segmentClass()}
              href={at({ view: "apps", page: undefined })}
              aria-current={board.view === "apps" ? "true" : undefined}
            >
              Apps × servers
            </Link>
            <Link
              className={segmentClass()}
              href={at({ view: "servers", page: undefined })}
              aria-current={board.view === "servers" ? "true" : undefined}
            >
              Servers × apps
            </Link>
          </Segmented>
        </div>

        <StateChips
          board={board}
          href={(state) => at({ state, page: undefined })}
        />

        <div className="gap-l flex flex-wrap">
          <Disclosure summary="Filters" open={filtered.length > 0}>
            <Filters action={path} method="get">
              <input type="hidden" name="view" value={board.view} />
              {board.state && (
                <input type="hidden" name="state" value={board.state} />
              )}
              <Field label="App" name="app">
                <input
                  type="search"
                  id="app"
                  name="app"
                  defaultValue={query.app}
                  placeholder="Service"
                />
              </Field>
              <Field label="Project" name="project">
                <select
                  id="project"
                  name="project"
                  defaultValue={query.project ?? ""}
                >
                  <option value="">All</option>
                  {board.projects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </Field>
              {LABEL_KEYS.map((key) => (
                <Field
                  key={key}
                  label={key.charAt(0).toUpperCase() + key.slice(1)}
                  htmlFor={key}
                  name={key}
                >
                  <select id={key} name={key} defaultValue={query[key] ?? ""}>
                    <option value="">All</option>
                    {(board.label_values[key] ?? []).map((v) => (
                      <option key={v} value={v}>
                        {v}
                      </option>
                    ))}
                  </select>
                </Field>
              ))}
              <Field label="Group by" name="group">
                <select
                  id="group"
                  name="group"
                  defaultValue={query.group ?? ""}
                >
                  <option value="">Automatic</option>
                  <option value="none">Nothing</option>
                  {LABEL_KEYS.map((key) => (
                    <option key={key} value={key}>
                      {key.charAt(0).toUpperCase() + key.slice(1)}
                    </option>
                  ))}
                </select>
              </Field>
              <Button type="submit">Apply</Button>
              {Object.keys(board.filters).some((k) => k !== "view") && (
                <ButtonLink
                  href={pathWith(path, {}, { view: board.view }, "everything")}
                  variant="plain"
                >
                  Clear
                </ButtonLink>
              )}
            </Filters>
          </Disclosure>
          <Disclosure summary="What do these mean?">
            <Facts>
              {STATES.map((state) => (
                <Fragment key={state}>
                  <dt>
                    <StateBadge state={state} />
                  </dt>
                  <dd>{MEANINGS[state]}</dd>
                </Fragment>
              ))}
            </Facts>
          </Disclosure>
        </div>

        {board.groups.length === 0 ? (
          <EmptyState
            title={
              board.projects.length === 0
                ? "Nothing to show yet"
                : "Nothing matches these filters"
            }
            icon="board"
          >
            {board.projects.length === 0 ? (
              <ButtonLink href="/projects/new">
                Connect your infra repository
              </ButtonLink>
            ) : (
              <ButtonLink href={pathWith(path, {}, { view: board.view })}>
                Clear filters
              </ButtonLink>
            )}
          </EmptyState>
        ) : (
          <>
            <Matrix board={board} />
            <p className="txt-small txt-muted">
              Each cell is the version a server runs. Green matches Git, a
              different version is drifted, a cross is missing, and dashed means
              the agent is silent or there is nothing to compare yet.
            </p>
          </>
        )}

        <Pagination
          label={`Page ${board.page} of ${board.pages}`}
          previous={board.page > 1 ? at({ page: board.page - 1 }) : undefined}
          next={
            board.page < board.pages ? at({ page: board.page + 1 }) : undefined
          }
        />
      </section>
    </div>
  )
}
