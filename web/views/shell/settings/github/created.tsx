import { useEffect, useRef } from "react";
import { useCrumbs } from "@/components/crumbs";
import { Link } from "@/components/link";
import { Spinner } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
import { problemsOf, useAction } from "@/lib/api/action";
import { useSearchParams } from "@/lib/navigation";
import { toSentence } from "@/lib/text";
import { createGitHubApp } from "../changes";

// GitHubCreated is where GitHub sends the browser back to once it made the
// App: the code it sent is turned into the App, kept, and then Settings ·
// GitHub opens, to install it.
export const GitHubCreated = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "GitHub", href: "/settings/github" }
  ]);
  const search = useSearchParams();
  const code = search.get("code") ?? "";
  const state = search.get("state") ?? "";
  const keep = useAction({
    run: () => createGitHubApp(code, state),
    done: () => ({
      notice: "GitHub App made. Install it on the accounts you build from.",
      to: "/settings/github"
    })
  });
  // The code works once: it is sent once, whatever renders twice.
  const sent = useRef(false);
  useEffect(() => {
    if (sent.current || code === "") return;
    sent.current = true;
    keep.mutate();
  }, [code, keep]);
  const problems = problemsOf(keep.error);
  const why =
    problems.error ??
    (problems.errors?.state
      ? "GitHub's answer didn't come from a form Meridian made in the last hour."
      : `GitHub refused the code: ${toSentence(problems.errors?.code ?? [])}`);
  return (
    <SettingsTab title="GitHub">
      {code === "" ? (
        <Alert tone="bad" title="GitHub sent no code">
          <p>
            <Link href="/settings/github">Make the App again</Link>.
          </p>
        </Alert>
      ) : keep.isError ? (
        <Alert tone="bad" title="The GitHub App wasn't kept">
          <p>{why}</p>
          <p>
            <Link href="/settings/github">Make it again</Link>, and delete the
            one GitHub made on GitHub.
          </p>
        </Alert>
      ) : (
        <p className="flex items-center gap-2 text-ink-muted">
          <Spinner /> Keeping the GitHub App…
        </p>
      )}
    </SettingsTab>
  );
};
