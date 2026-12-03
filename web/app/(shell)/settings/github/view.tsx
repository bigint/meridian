"use client";

import { useQuery } from "@tanstack/react-query";
import { AlertBox, Badge, PageHeader, TitledSection } from "@/components/page";
import { Pending, Skeleton } from "@/components/pending";
import { Button, buttonClass } from "@/components/ui/button";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { ApiError } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";

// GitHub: make Meridian's App, install it, and the repositories it reads.
export function GitHubView() {
  const read = useQuery(queries.github());
  const repos = useQuery({
    ...queries.githubRepos(),
    enabled: read.data?.connected === true
  });
  if (!read.data) return <Pending queries={[read]} />;
  const github = read.data;

  return (
    <>
      <PageHeader
        title="GitHub"
        meta="Meridian makes a GitHub App for itself, then reads the repositories you install it on and hears their pushes."
      />
      <div className="flex max-w-3xl flex-col gap-5">
        <Card>
          <CardHeader>1. Create the GitHub App</CardHeader>
          <CardBody>
            {github.connected ? (
              <p className="text-ink-muted">
                Meridian has its App, <Badge mono>{github.slug}</Badge>. Its key
                and webhook secret are sealed in the database.
              </p>
            ) : github.can_create ? (
              // The manifest flow: GitHub makes the App from this form, then
              // sends the browser back to /github/callback.
              <form
                method="post"
                action={github.create_url}
                className="flex flex-col items-start gap-3"
              >
                <p className="text-ink-muted">
                  GitHub asks you to name it and pick the account it belongs to,
                  then brings you back here.
                </p>
                <input type="hidden" name="manifest" value={github.manifest} />
                <Button type="submit" variant="primary">
                  Create GitHub App
                </Button>
              </form>
            ) : (
              <AlertBox tone="warn" title="Set MERIDIAN_SECRETS_KEY first">
                Meridian keeps the App&apos;s key sealed with it.
              </AlertBox>
            )}
          </CardBody>
        </Card>

        <Card>
          <CardHeader>2. Install it on your repositories</CardHeader>
          <CardBody>
            {github.install_url ? (
              <div className="flex flex-col items-start gap-3">
                <p className="text-ink-muted">
                  Pick the repositories Meridian may build. Come back to add
                  more at any time.
                </p>
                <a className={buttonClass("default")} href={github.install_url}>
                  Install
                </a>
              </div>
            ) : (
              <p className="text-ink-muted">After the App is created.</p>
            )}
          </CardBody>
        </Card>

        {github.connected && (
          <TitledSection
            title="Connected repositories"
            count={repos.data?.repos.length ?? 0}
          >
            {repos.isPending ? (
              <Skeleton />
            ) : repos.data ? (
              <TableWrap>
                <Table>
                  <thead>
                    <tr>
                      <th scope="col">Repository</th>
                      <th scope="col">Default branch</th>
                    </tr>
                  </thead>
                  <tbody>
                    {repos.data.repos.map((repo) => (
                      <tr key={repo.full_name}>
                        <th scope="row" className="whitespace-nowrap">
                          {repo.full_name}
                          {repo.private && (
                            <>
                              {" "}
                              <Badge>private</Badge>
                            </>
                          )}
                        </th>
                        <td className="whitespace-nowrap">
                          {repo.default_branch}
                        </td>
                      </tr>
                    ))}
                    {repos.data.repos.length === 0 && (
                      <EmptyRow columns={2}>
                        No repositories yet: install the App on some.
                      </EmptyRow>
                    )}
                  </tbody>
                </Table>
              </TableWrap>
            ) : (
              <AlertBox tone="bad" title="GitHub didn't list the repositories">
                {(repos.error instanceof ApiError && repos.error.said) ||
                  "Try again in a minute."}
              </AlertBox>
            )}
          </TitledSection>
        )}
      </div>
    </>
  );
}
