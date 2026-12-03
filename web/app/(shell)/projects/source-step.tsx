"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { AlertBox } from "@/components/page";
import { Pending, Spinner } from "@/components/pending";
import { Card, CardBody } from "@/components/ui/card";
import { ApiError } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import { ImageForm, RepoForm } from "./[id]/new/service-form";

// SourceStep is the second step of making a service: the form for the
// source picked, for project projectId or, with none, for a new project.
export function SourceStep({
  source,
  projectId
}: {
  source: "repo" | "image";
  projectId?: number;
}) {
  if (source === "image") {
    return (
      <Card>
        <CardBody>
          <ImageForm projectId={projectId} />
        </CardBody>
      </Card>
    );
  }
  return <RepoStep projectId={projectId} />;
}

function RepoStep({ projectId }: { projectId?: number }) {
  const github = useQuery(queries.github());
  const repos = useQuery(queries.githubRepos());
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
      <AlertBox tone="warn" title="Connect GitHub first">
        <p>
          Meridian reads repositories through its GitHub App or a token.{" "}
          <Link href="/integrations/github">
            Set it up in Integrations → GitHub
          </Link>
          , then come back.
        </p>
      </AlertBox>
    );
  }
  const [first, ...rest] = repos.data.repos;
  return (
    <Card>
      <CardBody>
        {first === undefined ? (
          <p className="text-ink-muted">
            No repositories yet.{" "}
            <Link href="/integrations/github">Install the GitHub App</Link> on
            some, then come back.
          </p>
        ) : (
          <RepoForm projectId={projectId} repos={[first, ...rest]} />
        )}
      </CardBody>
    </Card>
  );
}
