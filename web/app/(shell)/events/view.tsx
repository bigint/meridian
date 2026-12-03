"use client";

import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "next/navigation";
import { KINDS, kindLabel, kindOf } from "@/components/activity/kinds";
import { Days } from "@/components/activity/rows";
import { Chip, Pagination } from "@/components/board";
import { useCrumbs } from "@/components/crumbs";
import { EmptyState, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { Field, Filters } from "@/components/ui/field";
import { queries } from "@/lib/api/queries";
import { pathWith } from "@/lib/drift";

// Activity: what happened, newest first, a day at a time.
export function EventsView() {
  useCrumbs([{ label: "Activity", href: "/events" }]);
  const search = useSearchParams();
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

  return (
    <div className="flex flex-col gap-5">
      <PageHeader
        title="Activity"
        meta="Everything Meridian did, and who asked for it, newest first"
      />

      <div className="flex flex-col gap-3">
        {/* biome-ignore lint/a11y/useSemanticElements: a group of links, not form controls, so not a fieldset */}
        <div
          className="flex flex-wrap items-center gap-1.5"
          role="group"
          aria-label="Filter by kind"
        >
          <Chip label="All" current={!actionName} href="/events" />
          {KINDS.map((kind) => (
            <Chip
              key={kind}
              label={kindLabel(kind)}
              current={actionName === `${kind}.`}
              href={pathWith("/events", {}, { action_name: `${kind}.` })}
            />
          ))}
        </div>
        <Filters action="/events" key={search.toString()}>
          <Field
            label="Action starts with"
            name="action_name"
            className="w-80 max-w-full"
          >
            <input
              type="search"
              id="action_name"
              name="action_name"
              defaultValue={actionName}
              placeholder="deployment.queued"
            />
          </Field>
          <Button type="submit">Apply</Button>
          <span className="pb-1.5 text-xs text-ink-muted">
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
}
