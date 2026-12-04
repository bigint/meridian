"use client";

import { AnimatePresence, motion } from "motion/react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { cx } from "@/lib/cx";
import { usePose } from "@/lib/motion";
import { Icon, type IconName } from "./icon";

type Result = { kind: "app" | "server" | "project"; id: number; name: string };

const KINDS: Record<
  Result["kind"],
  { path: string; icon: IconName; label: string }
> = {
  app: { path: "/services", icon: "apps", label: "Service" },
  server: { path: "/servers", icon: "servers", label: "Server" },
  project: { path: "/projects", icon: "projects", label: "Project" }
};

const href = (r: Result) => `${KINDS[r.kind].path}/${r.id}`;

// The top bar's search: results appear as you type; Enter opens the first
// match. Each answer says what it answers, and Enter waits for the answer to
// what the box says now. The list drops in with the first answer and stays
// while you type, dimmed until the answer to the new query arrives, so it
// doesn't flicker on every key.
export const Search = () => {
  const router = useRouter();
  const pose = usePose("menu");
  const [query, setQuery] = useState("");
  const [answer, setAnswer] = useState<{ q: string; results: Result[] } | null>(
    null
  );
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const opening = useRef(false);
  const current = useRef("");

  useEffect(() => () => clearTimeout(timer.current), []);

  const ask = async (q: string) => {
    if (!q.trim()) {
      setAnswer(null);
      return;
    }
    try {
      const response = await fetch(`/api/jump?q=${encodeURIComponent(q)}`, {
        headers: { accept: "application/json" },
        credentials: "same-origin"
      });
      if (!response.ok) return;
      const body = (await response.json()) as { results: Result[] };
      if (current.current !== q) return;
      setAnswer({ q, results: body.results });
      const first = body.results[0];
      if (opening.current && first) {
        opening.current = false;
        router.push(href(first));
      }
    } catch {
      // Search is a convenience: a failed answer leaves the box as it was.
    }
  };

  const change = (q: string) => {
    setQuery(q);
    current.current = q;
    opening.current = false;
    clearTimeout(timer.current);
    timer.current = setTimeout(() => ask(q), 120);
  };

  const key = (event: React.KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Escape") {
      clearTimeout(timer.current);
      opening.current = false;
      change("");
      setAnswer(null);
      return;
    }
    if (event.key !== "Enter" || event.nativeEvent.isComposing) return;
    event.preventDefault();
    const first = answer?.q === query ? answer.results[0] : undefined;
    if (first) {
      router.push(href(first));
    } else if (query.trim() && answer?.q !== query) {
      clearTimeout(timer.current);
      opening.current = true;
      ask(query);
    }
  };

  const shown = answer && query.trim() ? answer : null;
  const stale = shown !== null && shown.q !== query;

  return (
    <search className="relative block w-full max-w-96">
      <form onSubmit={(e) => e.preventDefault()}>
        <label htmlFor="jump-q" className="sr-only">
          Search apps, servers and projects
        </label>
        <Icon
          name="search"
          className="pointer-events-none absolute start-2.5 top-1/2 size-4 -translate-y-1/2 text-ink-faint"
        />
        <input
          type="search"
          id="jump-q"
          name="q"
          placeholder="Search apps, servers and projects"
          autoComplete="off"
          value={query}
          onChange={(e) => change(e.target.value)}
          onKeyDown={key}
          className="h-8 max-w-none ps-8 text-xs"
        />
      </form>
      <div className="absolute inset-x-0 top-full z-20 mt-1">
        <AnimatePresence>
          {shown && (
            <motion.div
              key="results"
              {...pose}
              className={cx(
                "origin-top",
                // Its own opacity is the pose's; the dim is on what's inside.
                "*:transition-opacity *:duration-150",
                stale && "*:opacity-60"
              )}
              aria-busy={stale || undefined}
            >
              {shown.results.length > 0 ? (
                <ul className="overflow-hidden rounded-md border border-line bg-canvas py-1 shadow-lg">
                  {shown.results.map((r) => (
                    <li key={`${r.kind}-${r.id}`}>
                      <Link
                        href={href(r)}
                        onClick={() => change("")}
                        className="flex items-center gap-2 px-2.5 py-1.5 text-sm text-ink hover:bg-raised focus:bg-raised focus:outline-none icons:size-4 icons:text-ink-faint"
                      >
                        <Icon name={KINDS[r.kind].icon} />
                        <span className="truncate">{r.name}</span>
                        <span className="ms-auto text-xs text-ink-faint">
                          {KINDS[r.kind].label}
                        </span>
                      </Link>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="overflow-hidden rounded-md border border-line bg-canvas px-2.5 py-2 text-xs text-ink-muted shadow-lg">
                  Nothing called “{shown.q.trim()}”.
                </p>
              )}
            </motion.div>
          )}
        </AnimatePresence>
      </div>
    </search>
  );
};
