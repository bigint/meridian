import { useQuery } from "@tanstack/react-query";
import { Icon, type IconName } from "@/components/icon";
import { Link } from "@/components/link";
import { Tile } from "@/components/projects/parts";
import { dotClass } from "@/components/ui/status";
import type { Tone } from "@/components/ui/tone";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";

interface SourceChoice {
  value: "repo" | "image" | "empty";
  icon: IconName;
  title: string;
  description: string;
}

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

const useFoot = (): Record<
  SourceChoice["value"],
  { tone: Tone; text: string }
> => {
  const github = useQuery(queries.github());
  const connected = github.data?.connected === true;
  const repos = useQuery({ ...queries.githubRepos(), enabled: connected });
  return {
    repo: connected
      ? {
          tone: "ok",
          text: repos.data
            ? `Connected · ${repos.data.repos.length} repositories`
            : "Connected"
        }
      : github.data
        ? { tone: "warn", text: "Connect GitHub in Settings first" }
        : { tone: "mute", text: "Checking GitHub" },
    image: { tone: "ok", text: "Any registry the servers can reach" },
    empty: { tone: "mute", text: "Nothing runs yet" }
  };
};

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
        const blocked = !compact && c.value === "repo" && note.tone === "warn";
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
            : "border-line bg-canvas hover:border-line-strong"
        );
        return (
          <Link
            key={c.value}
            href={blocked ? "/settings/github" : `${base}?source=${c.value}`}
            aria-current={on ? "true" : undefined}
            aria-describedby={blocked ? reason : undefined}
            className={look}
          >
            {body}
          </Link>
        );
      })}
    </section>
  );
};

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
