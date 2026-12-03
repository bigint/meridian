import Link from "next/link";
import { Icon, type IconName } from "@/components/icon";

export type SourceChoice = {
  value: string;
  icon: IconName;
  title: string;
  description: string;
};

export const repoChoice: SourceChoice = {
  value: "repo",
  icon: "repo",
  title: "GitHub repo",
  description: "Meridian builds it, and deploys every push to its branch."
};

export const imageChoice: SourceChoice = {
  value: "image",
  icon: "image",
  title: "Docker image",
  description: "Runs an image from a public registry, as it is."
};

export const emptyChoice: SourceChoice = {
  value: "empty",
  icon: "empty",
  title: "Empty project",
  description: "Start with nothing, and add services later."
};

// SourcePicker is the first step of making something: one large link per
// place it can come from.
export function SourcePicker({
  base,
  choices
}: {
  base: string;
  choices: SourceChoice[];
}) {
  return (
    <ul className="flex flex-col gap-2" aria-label="What to deploy">
      {choices.map((c) => (
        <li key={c.value}>
          <Link
            href={`${base}?source=${c.value}`}
            className="group flex items-center gap-4 rounded-lg border border-line bg-canvas px-4 py-3.5 hover:border-accent focus-visible:border-accent"
          >
            <span className="grid size-9 shrink-0 place-items-center rounded-md border border-line text-ink-muted group-hover:text-accent">
              <Icon name={c.icon} size={18} />
            </span>
            <span className="flex flex-col">
              <span className="font-medium text-ink">{c.title}</span>
              <span className="text-ink-muted">{c.description}</span>
            </span>
            <Icon name="next" className="ms-auto text-ink-muted" />
          </Link>
        </li>
      ))}
    </ul>
  );
}

// BackToSources goes back to the first step.
export function BackToSources({ base }: { base: string }) {
  return (
    <Link
      href={base}
      className="inline-flex items-center gap-1 self-start text-ink-muted hover:text-ink"
    >
      <Icon name="previous" />
      Choose another source
    </Link>
  );
}
