import type { Metadata } from "next"
import { Avatar } from "@/components/avatar"
import { Disclosure, Pagination } from "@/components/board"
import { EmptyState, PageHeader } from "@/components/page"
import type { components } from "@/lib/api/schema"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { param, pathWith } from "@/lib/drift"
import { Button } from "@/components/ui/button"
import { Field, Filters } from "@/components/ui/field"
import {
  Row,
  RowBody,
  RowMeta,
  Rows,
  RowTitle,
  RowTrail,
} from "@/components/ui/row"

export const metadata: Metadata = { title: "Activity · Meridian" }

type EventInfo = components["schemas"]["EventInfo"]

const DAY = 24 * 60 * 60 * 1000

// A day's heading: Today, Yesterday, or the weekday and date, in UTC.
function dayTitle(day: string, now: Date): string {
  const today = now.toISOString().slice(0, 10)
  const yesterday = new Date(now.getTime() - DAY).toISOString().slice(0, 10)
  if (day === today) return "Today"
  if (day === yesterday) return "Yesterday"
  return new Date(`${day}T00:00:00Z`).toLocaleDateString("en-US", {
    weekday: "long",
    month: "long",
    day: "numeric",
    timeZone: "UTC",
  })
}

export default async function EventsPage({
  searchParams,
}: {
  searchParams: Promise<{
    action_name?: string | string[]
    page?: string | string[]
  }>
}) {
  const raw = await searchParams
  const actionName = param(raw.action_name)?.trim() || undefined
  const asked = Number.parseInt(param(raw.page) ?? "", 10)
  const data = pageData(
    await (
      await api()
    ).GET("/api/events", {
      params: {
        query: {
          action: actionName,
          page: Number.isSafeInteger(asked) ? asked : undefined,
        },
      },
    }),
    "/events",
  )
  const days = new Map<string, EventInfo[]>()
  for (const event of data.events) {
    const day = event.created_at.slice(0, 10)
    days.set(day, [...(days.get(day) ?? []), event])
  }
  const now = new Date()
  const query = { action_name: actionName }

  return (
    <>
      <PageHeader
        title="Activity"
        meta="Everything Meridian did, and who asked for it."
      />

      <Disclosure summary="Filters" open={Boolean(actionName)}>
        <Filters action="/events" method="get">
          <Field label="Action starts with" name="action_name">
            <input
              type="search"
              id="action_name"
              name="action_name"
              defaultValue={actionName}
              placeholder="app.deploy"
            />
          </Field>
          <Button type="submit">Apply</Button>
        </Filters>
      </Disclosure>

      {data.events.length === 0 && (
        <EmptyState
          title={
            actionName
              ? `No action starts with ${actionName}`
              : "Nothing has happened yet"
          }
          icon="activity"
        />
      )}

      <div className="flex flex-col gap-5">
        {[...days].map(([day, events]) => (
          <section key={day} aria-label={day} className="flex flex-col gap-2">
            <h2 className="flex items-center gap-2 text-sm">
              {dayTitle(day, now)}
              <span className="font-mono text-xs font-normal text-ink-faint">
                {day}
              </span>
            </h2>
            <Rows>
              {events.map((event) => (
                <Row key={event.id}>
                  <Avatar name={event.actor_name} small />
                  <RowBody>
                    <RowTitle>{event.summary}</RowTitle>
                    <RowMeta>
                      {event.actor_name} · <code>{event.action}</code>
                      {event.commit && (
                        <>
                          {" "}
                          · <code>{event.commit.slice(0, 7)}</code>
                        </>
                      )}
                      {event.pull_request && (
                        <>
                          {" "}
                          ·{" "}
                          <a
                            href={event.pull_request}
                            className="text-accent hover:underline"
                          >
                            pull request
                          </a>
                        </>
                      )}
                      {event.ci_url && (
                        <>
                          {" "}
                          ·{" "}
                          <a
                            href={event.ci_url}
                            className="text-accent hover:underline"
                            target="_blank"
                            rel="noopener"
                          >
                            CI run ↗
                          </a>
                        </>
                      )}
                    </RowMeta>
                  </RowBody>
                  <RowTrail>
                    <time dateTime={event.created_at} className="font-mono">
                      {event.created_at.slice(11, 16)}
                    </time>
                  </RowTrail>
                </Row>
              ))}
            </Rows>
          </section>
        ))}
      </div>

      <Pagination
        label={`Page ${data.page}`}
        previousLabel="Newer"
        nextLabel="Older"
        previous={
          data.page > 1
            ? pathWith("/events", query, { page: data.page - 1 })
            : undefined
        }
        next={
          data.more
            ? pathWith("/events", query, { page: data.page + 1 })
            : undefined
        }
      />
    </>
  )
}
