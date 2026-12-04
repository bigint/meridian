"use client";

import { useQuery } from "@tanstack/react-query";
import { useRouter, useSearchParams } from "next/navigation";
import { KINDS, kindLabel, kindOf } from "@/components/activity/kinds";
import { Days } from "@/components/activity/rows";
import { Pagination } from "@/components/board";
import { useCrumbs } from "@/components/crumbs";
import { EmptyState, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { Field, Filters } from "@/components/ui/field";
import { queries } from "@/lib/api/queries";
import { pathWith } from "@/lib/drift";

// Activity: what happened, newest first, a day at a time.
export const EventsView = () => {
  useCrumbs([{ label: "Activity", href: "/events" }]);
  const search = useSearchParams();
  const router = useRouter();
  const actionName = search.get("action_name")?.trim() || undefined;
  const asked = Number.parseInt(search.get("page") ?? "", 10);
  const read = useQuery(
    queries.events({
      action: actionName,
      page: Number.isSafeInteger(asked) ? asked : undefined
    })
  );
  if (!read.data) return <Pending queries={[read]} />;
  const data = read.data;
  const query = { action_name: actionName };
  const picked = actionName ? kindOf(actionName) : undefined;
  // The dropdown shows a kind only while the filter is exactly that kind.
  const kindValue =
    picked && actionName === `${picked}.` && KINDS.includes(picked)
      ? `${picked}.`
      : "";
  const options = [
    { value: "", label: "All" },
    ...KINDS.map((kind) => ({ value: `${kind}.`, label: kindLabel(kind) }))
  ];

  return (
    <div className="flex flex-col gap-5">
      <PageHeader
        title="Activity"
        meta="Everything Meridian did, and who asked for it, newest first"
      />

      <div className="flex flex-col gap-3">
        <Filters action="/events">
          <Field label="Kind" name="kind" htmlFor="kind">
            {/* No name: it navigates on its own and stays out of the query. */}
            <select
              id="kind"
              value={kindValue}
              onChange={(event) =>
                router.push(
                  pathWith(
                    "/events",
                    {},
                    { action_name: event.target.value || undefined }
                  )
                )
              }
            >
              {options.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Action starts with"
            name="action_name"
            className="w-80 max-w-full"
          >
            {/* Keyed so it reads the URL again when the filter changes; the
                rest of the form stays, so focus stays on the Kind button. */}
            <input
              key={actionName ?? ""}
              type="search"
              id="action_name"
              name="action_name"
              defaultValue={actionName}
              placeholder="deployment.queued"
            />
          </Field>
          <Button type="submit">Apply</Button>
          <span className="flex h-8 items-center text-xs text-ink-muted">
            Page {data.page}
            {picked && ` · ${kindLabel(picked)}`}
          </span>
        </Filters>
      </div>

      <section className="flex min-w-0 flex-col gap-4">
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
        <Days events={data.events} />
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
      </section>
    </div>
  );
};
