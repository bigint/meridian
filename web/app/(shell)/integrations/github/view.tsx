"use client";

import { useQuery } from "@tanstack/react-query";
import { ConfirmButton } from "@/components/confirm-button";
import { AlertBox, Badge, PageHeader, TitledSection } from "@/components/page";
import { Pending, Spinner } from "@/components/pending";
import { Button, buttonClass } from "@/components/ui/button";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Field, Fields } from "@/components/ui/field";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { ApiError } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { deleteGitHubToken, saveGitHubToken } from "../changes";

type Status = components["schemas"]["GitHubStatus"];

// TokenCard keeps a personal access token, used while Meridian has no App.
function TokenCard({ github }: { github: Status }) {
  const save = useAction({
    run: saveGitHubToken,
    done: () => ({ notice: "GitHub token saved." })
  });
  const remove = useAction({
    run: deleteGitHubToken,
    alert: true,
    done: () => ({ notice: "GitHub token removed." })
  });
  const state = problemsOf(save.error);
  const from = github.token_from;
  return (
    <Card>
      <CardHeader>Or a personal access token</CardHeader>
      <CardBody>
        <form
          onSubmit={onSubmit((fields, form) =>
            // The token is never left in the form.
            save.mutate(fields, { onSettled: () => clear(form, "token") })
          )}
          className="flex flex-col items-start gap-3"
        >
          <p className="text-ink-muted">
            {from === "settings"
              ? "Meridian reads GitHub with the token saved here. A new one replaces it."
              : from === "environment"
                ? "Meridian reads GitHub with GITHUB_TOKEN from its environment. A token saved here wins over it."
                : "Without an App, Meridian can read GitHub with a token. It needs read access to the repositories' contents; GitHub can't send pushes to it, so Meridian polls every minute."}
          </p>
          {state.error && <AlertBox tone="bad">{state.error}</AlertBox>}
          <Fields>
            <Field label="Token" name="token" errors={state.errors}>
              <input
                type="password"
                name="token"
                id="token"
                autoComplete="off"
                spellCheck={false}
                placeholder="github_pat_…"
                required
              />
            </Field>
          </Fields>
          <div className="flex gap-2">
            <Button type="submit" disabled={save.isPending}>
              Save token
            </Button>
            {from === "settings" && (
              <ConfirmButton
                message="Remove the GitHub token saved here?"
                variant="plain-danger"
                disabled={remove.isPending}
                onConfirm={() => remove.mutate()}
              >
                Remove
              </ConfirmButton>
            )}
          </div>
        </form>
      </CardBody>
    </Card>
  );
}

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

        {!github.connected && <TokenCard github={github} />}

        {github.connected && (
          <TitledSection
            title="Connected repositories"
            count={repos.data?.repos.length ?? 0}
          >
            {repos.isPending ? (
              <Spinner />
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
