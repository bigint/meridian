"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { Icon, type IconName } from "@/components/icon";
import { Tile } from "@/components/projects/parts";
import { dotClass } from "@/components/ui/status";
import type { Tone } from "@/components/ui/tone";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";

type SourceChoice = {
  value: "repo" | "image" | "empty";
  icon: IconName;
  title: string;
  description: string;
};

export const repoChoice: SourceChoice = {
  value: "repo",
  icon: "repo",
  title: "GitHub repository",
  description:
    "Build from a branch with its Dockerfile or Railpack, then redeploy on every push."
};

export const imageChoice: SourceChoice = {
  value: "image",
  icon: "image",
  title: "Docker image",
  description:
    "Run a prebuilt image from Docker Hub, GHCR or another registry. No build step."
};

export const emptyChoice: SourceChoice = {
  value: "empty",
  icon: "empty",
  title: "Empty project",
  description:
    "Make the project now and add services, variables and domains when you are ready."
};

// What each card says at its foot, from what Meridian knows.
const useFoot = (): Record<
  SourceChoice["value"],
  { tone: Tone; text: string }
> => {
  const github = useQuery(queries.github());
  const repos = useQuery(queries.githubRepos());
  const connected = github.data?.connected;
  return {
    repo: connected
      ? {
          tone: "ok",
          text: repos.data
            ? `Connected · ${repos.data.repos.length} repositories`
            : "Connected"
        }
      : github.data
        ? { tone: "warn", text: "Connect GitHub first" }
        : { tone: "mute", text: "Checking GitHub" },
    image: { tone: "ok", text: "Any registry the servers can reach" },
    empty: { tone: "mute", text: "Nothing runs yet" }
  };
};

// SourcePicker is the first step of making something: a card for each
// place it can come from. A repository needs GitHub connected first. With
// current set, the cards are toggles and that one is chosen.
export const SourcePicker = ({
  base,
  choices,
  current
}: {
  base: string;
  choices: SourceChoice[];
  current?: string;
}) => {
  const foot = useFoot();
  const compact = current !== undefined;
  return (
    <section className="grid grid-cols-auto-sm gap-3" aria-label="Source">
      {choices.map((c) => {
        const note = foot[c.value];
        const blocked = c.value === "repo" && note.tone === "warn";
        const on = current === c.value;
        const reason = `source-${c.value}-note`;
        const body = (
          <>
            <Tile icon={c.icon} size={compact ? "md" : "lg"} />
            <span className="flex flex-1 flex-col gap-1.5">
              <span className="text-sm font-semibold">{c.title}</span>
              <span className="text-xs text-ink-muted">{c.description}</span>
              {!compact && (
                <span
                  id={reason}
                  className="mt-auto inline-flex items-center gap-1.5 pt-3 text-xs text-ink-muted"
                >
                  <span className={dotClass(note.tone)} aria-hidden="true" />
                  {note.text}
                </span>
              )}
            </span>
            {on && <Icon name="copied" className="text-accent" />}
          </>
        );
        const look = cx(
          "flex gap-3 rounded-card border p-4 text-start",
          compact ? "items-start" : "min-h-44 flex-col p-5",
          on
            ? "border-accent bg-accent-soft"
            : blocked && !compact
              ? "cursor-not-allowed border-line bg-surface"
              : "border-line bg-canvas hover:border-line-strong"
        );
        // A repository can't be picked until GitHub is connected: the card
        // stays in the tab order, says why, and does nothing.
        return blocked && !compact ? (
          <button
            key={c.value}
            type="button"
            aria-disabled="true"
            aria-describedby={reason}
            className={look}
          >
            {body}
          </button>
        ) : (
          <Link
            key={c.value}
            href={`${base}?source=${c.value}`}
            aria-current={on ? "true" : undefined}
            className={look}
          >
            {body}
          </Link>
        );
      })}
    </section>
  );
};

// BackToSources goes back to the first step.
export const BackToSources = ({ base }: { base: string }) => {
  return (
    <Link
      href={base}
      className="inline-flex items-center gap-1 self-start text-ink-muted hover:text-ink"
    >
      <Icon name="previous" />
      Choose another source
    </Link>
  );
};
