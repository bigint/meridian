"use client";

import { useState } from "react";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";

type Repo = components["schemas"]["GitHubRepo"];

// The repositories to pick from, with a search box and a mark on the ones
// a project already builds.
export const RepoList = ({
  repos,
  value,
  onPick,
  usedBy
}: {
  repos: Repo[];
  value: string;
  onPick: (repo: Repo) => void;
  usedBy: Map<string, string[]>;
}) => {
  const [q, setQ] = useState("");
  const needle = q.trim().toLowerCase();
  const shown = repos.filter((r) => r.full_name.toLowerCase().includes(needle));
  return (
    <div className="overflow-hidden rounded-card border border-line">
      <div className="relative border-b border-line">
        <Icon
          name="search"
          className="pointer-events-none absolute start-2.5 top-2.5 size-4 text-ink-subtle"
        />
        <input
          type="search"
          id="repo-search"
          aria-label="Search repositories"
          placeholder={`Search ${repos.length} repositories`}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          className="w-full rounded-none border-0 ps-8"
        />
      </div>
      <ul aria-label="Repositories" className="max-h-80 overflow-y-auto">
        {shown.length === 0 && (
          <li className="px-4 py-3 text-sm text-ink-muted">
            No repository matches.
          </li>
        )}
        {shown.map((r) => {
          const on = r.full_name === value;
          const used = usedBy.get(r.full_name) ?? [];
          return (
            <li key={r.full_name}>
              <button
                type="button"
                aria-pressed={on}
                onClick={() => onPick(r)}
                className={cx(
                  "flex w-full cursor-pointer items-center gap-3 border-b border-line px-4 py-2.5 text-start last:border-b-0 hover:bg-surface",
                  on && "bg-accent-soft"
                )}
              >
                <Icon name="repo" className="text-ink-subtle" />
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-sm">{r.full_name}</span>
                    {r.private && <Badge>Private</Badge>}
                    {used.length > 0 && <Badge>in {used.join(", ")}</Badge>}
                  </span>
                  <span className="text-xs text-ink-muted">
                    default branch <code>{r.default_branch}</code>
                  </span>
                </span>
                {on && <Icon name="copied" className="text-accent" />}
              </button>
            </li>
          );
        })}
      </ul>
    </div>
  );
};
