"use client";

import { useQueries, useQuery } from "@tanstack/react-query";
import { queries } from "@/lib/api/queries";

// Which projects build from each repository, from every project's services.
export const useRepoUsage = (): Map<string, string[]> => {
  const projects = useQuery(queries.projects());
  const list = projects.data?.projects ?? [];
  const details = useQueries({
    queries: list.map((p) => queries.project(p.id))
  });
  const used = new Map<string, string[]>();
  for (const d of details) {
    for (const s of d.data?.services ?? []) {
      if (s.source.kind !== "repo" || !s.source.repo || !d.data) continue;
      const names = used.get(s.source.repo) ?? [];
      if (!names.includes(d.data.name)) names.push(d.data.name);
      used.set(s.source.repo, names);
    }
  }
  return used;
};

// The middle time a finished deploy took across the newest deployments, for
// the kind of deploy asked about (a repo builds, an image doesn't).
export const useTypicalDeploy = (
  kind: "repo" | "image"
): {
  seconds: number;
  count: number;
} | null => {
  const recent = useQuery(queries.recentDeployments({ limit: 20 }));
  const took = (recent.data?.deployments ?? [])
    .filter(
      (d) =>
        d.status === "active" &&
        d.started_at &&
        d.finished_at &&
        (kind === "repo") === (d.commit_sha !== "")
    )
    .map(
      (d) =>
        (Date.parse(d.finished_at ?? "") - Date.parse(d.started_at ?? "")) /
        1000
    )
    .filter((s) => Number.isFinite(s) && s >= 0)
    .sort((a, b) => a - b);
  const mid = took[Math.floor(took.length / 2)];
  return mid === undefined ? null : { seconds: mid, count: took.length };
};
