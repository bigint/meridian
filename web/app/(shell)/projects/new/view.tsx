"use client";

import { useSearchParams } from "next/navigation";
import { useCrumbs } from "@/components/crumbs";
import { NextSteps } from "@/components/projects/next-steps";
import { PageHead } from "@/components/projects/parts";
import { ButtonLink } from "@/components/ui/button";
import { cx } from "@/lib/cx";
import { ProjectForm } from "../project-form";
import {
  BackToSources,
  emptyChoice,
  imageChoice,
  repoChoice,
  SourcePicker
} from "../source-picker";
import { SourceStep } from "../source-step";

const step2 = {
  repo: "Configure the repository",
  image: "Configure the image",
  empty: "Name the project"
} as const;

const Steps = ({ source }: { source: keyof typeof step2 | undefined }) => {
  const dot = (on: boolean) =>
    cx(
      "grid size-6 place-items-center rounded-full text-xs font-medium",
      on ? "bg-accent text-accent-ink" : "bg-raised text-ink-muted"
    );
  return (
    <ol className="flex flex-wrap items-center gap-2" aria-label="Steps">
      <li className="inline-flex items-center gap-2">
        <span className={dot(!source)}>1</span>
        <span className="font-medium">Pick a source</span>
      </li>
      <li aria-hidden="true" className="h-px w-8 bg-line-strong" />
      <li
        className="inline-flex items-center gap-2"
        aria-current={source ? "step" : undefined}
      >
        <span className={dot(!!source)}>2</span>
        <span className={cx("font-medium", !source && "text-ink-muted")}>
          {source ? step2[source] : "Configure"}
        </span>
      </li>
    </ol>
  );
};

// New project, in two steps: what to deploy, then its details.
export const NewProjectView = () => {
  useCrumbs([
    { label: "Projects", href: "/projects" },
    { label: "New project", href: "/projects/new" }
  ]);
  const raw = useSearchParams().get("source");
  const source =
    raw === "repo" || raw === "image" || raw === "empty" ? raw : undefined;
  const base = "/projects/new";
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="New project"
        meta={
          <span>
            A project groups services that ship together. Start it from one
            service; add more later.
          </span>
        }
      >
        <ButtonLink href="/projects" variant="plain">
          Cancel
        </ButtonLink>
      </PageHead>
      <Steps source={source} />
      {!source && (
        <SourcePicker
          base={base}
          choices={[repoChoice, imageChoice, emptyChoice]}
        />
      )}
      {source && <BackToSources base={base} />}
      {(source === "repo" || source === "image") && (
        <SourceStep
          source={source}
          summary={() => <NextSteps source={source} />}
        />
      )}
      {source === "empty" && (
        <div className="flex flex-wrap items-start gap-6">
          <ProjectForm />
          <NextSteps source="empty" />
        </div>
      )}
    </div>
  );
};
