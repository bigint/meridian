"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { AlertBox } from "@/components/page";
import { Pending, Spinner } from "@/components/pending";
import type { Draft } from "@/components/projects/service-summary";
import { useRepoUsage } from "@/components/projects/usage";
import { ApiError } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import { ImageForm, RepoForm } from "./[id]/new/service-form";

// SourceStep is the second step of making a service: the form for the
// source picked, for project projectId or, with none, for a new project.
// summary draws the aside beside the form from what is typed so far.
export const SourceStep = ({
  source,
  projectId,
  summary
}: {
  source: "repo" | "image";
  projectId?: number;
  summary: (draft: Draft) => React.ReactNode;
}) => {
  if (source === "image") {
    return <ImageForm projectId={projectId} summary={summary} />;
  }
  return <RepoStep projectId={projectId} summary={summary} />;
};

const RepoStep = ({
  projectId,
  summary
}: {
  projectId?: number;
  summary: (draft: Draft) => React.ReactNode;
}) => {
  const github = useQuery(queries.github());
  const repos = useQuery(queries.githubRepos());
  const usedBy = useRepoUsage();
  if (!github.data) return <Pending queries={[github]} />;
  if (repos.isPending) return <Spinner />;
  if (!repos.data) {
    return github.data.connected ? (
      <AlertBox tone="bad" title="GitHub didn't list the repositories">
        <p>
          {(repos.error instanceof ApiError && repos.error.said) ||
            "Try again in a minute."}
        </p>
      </AlertBox>
    ) : (
      <NoGithub />
    );
  }
  const [first, ...rest] = repos.data.repos;
  if (first === undefined) {
    return (
      <p className="text-ink-muted">
        GITHUB_PAT can&apos;t read any repositories yet.{" "}
        <Link href="/settings/github">Check it in Settings</Link>, then come
        back.
      </p>
    );
  }
  return (
    <RepoForm
      projectId={projectId}
      repos={[first, ...rest]}
      usedBy={usedBy}
      summary={summary}
    />
  );
};

// NoGithub is the warning that a repository needs GitHub connected first.
const NoGithub = () => {
  return (
    <AlertBox tone="warn" title="Connect GitHub first">
      <p>
        Meridian reads your repositories with a GitHub personal access token,
        and there isn&apos;t one yet.{" "}
        <Link href="/settings/github">Set GITHUB_PAT in Settings</Link>, then
        come back. Docker images and empty projects work without it.
      </p>
    </AlertBox>
  );
};
