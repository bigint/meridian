import { useQuery } from "@tanstack/react-query";
import { Link } from "@/components/link";
import { Pending, Spinner } from "@/components/pending";
import type { Draft } from "@/components/projects/service-summary";
import { useRepoUsage } from "@/components/projects/usage";
import { ImageForm, RepoForm } from "@/components/service/service-form";
import { Alert } from "@/components/ui/alert";
import { ApiError } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";

export const SourceStep = ({
  source,
  projectId,
  summary
}: {
  source: "repo" | "image";
  projectId?: string;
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
  projectId?: string;
  summary: (draft: Draft) => React.ReactNode;
}) => {
  const github = useQuery(queries.github());
  const connected = github.data?.connected === true;
  const repos = useQuery({ ...queries.githubRepos(), enabled: connected });
  const usedBy = useRepoUsage();
  if (!github.data) return <Pending queries={[github]} />;
  if (!connected) return <NoGithub />;
  if (repos.isPending) return <Spinner />;
  if (!repos.data) {
    return (
      <Alert tone="bad" title="GitHub didn't list the repositories">
        <p>
          {(repos.error instanceof ApiError && repos.error.said) ||
            "Try again in a minute."}
        </p>
      </Alert>
    );
  }
  const [first, ...rest] = repos.data.repos;
  if (first === undefined) {
    return (
      <p className="text-ink-muted">
        The GitHub App isn&apos;t installed on any repositories yet.{" "}
        <Link href="/settings/github">Install it from Settings</Link>, then come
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

const NoGithub = () => {
  return (
    <Alert tone="warn" title="Connect GitHub first">
      <p>
        Meridian reads your repositories as a GitHub App, and there isn&apos;t
        one yet. <Link href="/settings/github">Make it in Settings</Link>, then
        come back. Docker images and empty projects work without it.
      </p>
    </Alert>
  );
};
