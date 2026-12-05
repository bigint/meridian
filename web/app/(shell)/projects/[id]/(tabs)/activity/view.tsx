"use client";

import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "next/navigation";
import { Days } from "@/components/activity/rows";
import { Pagination } from "@/components/board/pagination";
import { EmptyState } from "@/components/page";
import { Pending } from "@/components/pending";
import { useProject, useProjectCrumbs } from "@/components/projects/frame";
import { queries } from "@/lib/api/queries";
import { pathWith } from "@/lib/drift";

// A project's Activity tab: what happened to it and its services, newest
// first, a day at a time.
export const ProjectActivityView = () => {
  const project = useProject();
  useProjectCrumbs({ label: "Activity" });
  const asked = Number.parseInt(useSearchParams().get("page") ?? "", 10);
  const read = useQuery(
    queries.projectEvents(
      project.id,
      Number.isSafeInteger(asked) ? asked : undefined
    )
  );
  if (!read.data) return <Pending queries={[read]} />;
  const data = read.data;
  const base = `/projects/${project.id}/activity`;

  return (
    <section className="flex min-w-0 flex-col gap-4">
      {data.events.length === 0 && (
        <EmptyState
          title="Nothing has happened in this project yet"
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
            ? pathWith(base, {}, { page: data.page - 1 })
            : undefined
        }
        next={
          data.more ? pathWith(base, {}, { page: data.page + 1 }) : undefined
        }
      />
    </section>
  );
};
