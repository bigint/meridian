"use client";

import { useSearchParams } from "next/navigation";
import { PageHeader } from "@/components/page";
import { Card, CardBody } from "@/components/ui/card";
import { ProjectForm } from "../project-form";
import {
  BackToSources,
  emptyChoice,
  imageChoice,
  repoChoice,
  SourcePicker
} from "../source-picker";
import { SourceStep } from "../source-step";

const steps = {
  repo: "Pick a repository and the branch to deploy.",
  image: "Name the image to run.",
  empty: "Name the project."
} as const;

// New project, in two steps: what to deploy, then its details.
export function NewProjectView() {
  const raw = useSearchParams().get("source");
  const source =
    raw === "repo" || raw === "image" || raw === "empty" ? raw : undefined;
  const base = "/projects/new";
  return (
    <div className="mx-auto flex w-full max-w-xl flex-col gap-5 pt-4">
      <PageHeader
        title="New project"
        meta={source ? steps[source] : "What would you like to deploy?"}
      />
      {!source && (
        <SourcePicker
          base={base}
          choices={[repoChoice, imageChoice, emptyChoice]}
        />
      )}
      {source && <BackToSources base={base} />}
      {(source === "repo" || source === "image") && (
        <SourceStep source={source} />
      )}
      {source === "empty" && (
        <Card>
          <CardBody>
            <ProjectForm />
          </CardBody>
        </Card>
      )}
    </div>
  );
}
