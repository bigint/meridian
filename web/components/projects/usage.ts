import { useQuery } from "@tanstack/react-query";
import { queries } from "@/lib/api/queries";

export const useRepoUsage = (): Map<string, string[]> => {
  const projects = useQuery(queries.projects());
  const used = new Map<string, string[]>();
  for (const p of projects.data?.projects ?? []) {
    for (const s of p.services) {
      if (s.source.kind !== "repo" || !s.source.repo) continue;
      const names = used.get(s.source.repo) ?? [];
      if (!names.includes(p.name)) names.push(p.name);
      used.set(s.source.repo, names);
    }
  }
  return used;
};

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
        (kind === "repo") === (d.commit_sha !== null)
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
