import { useMutation, useQuery } from "@tanstack/react-query";
import { AuthCard, AuthPage } from "@/components/auth/auth-page";
import { ErrorSummary } from "@/components/form-errors";
import { Link } from "@/components/link";
import { Pending, Spinner } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, Fields } from "@/components/ui/field";
import { clear, onSubmit, problemsOf } from "@/lib/api/action";
import { ApiError } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import { startOver } from "@/lib/api/query-client";
import { acceptLink } from "./changes";

const labels: Record<string, string> = {
  name: "Name",
  password: "Password"
};

// An invite asks for a name and a password; a reset only a password.
export const LinkPage = ({ token }: { token: string }) => {
  const opening = useQuery(queries.firstRun());
  const link = useQuery(queries.link(token));
  if (!opening.data) return <Pending queries={[opening]} />;
  if (link.isPending) {
    return (
      <AuthPage version={opening.data.version} title="Meridian" intro="">
        <Spinner />
      </AuthPage>
    );
  }
  if (link.data) {
    const join = link.data.kind === "invite";
    const title = join ? "Join Meridian" : "Reset your password";
    return (
      <AuthPage
        version={opening.data.version}
        title={title}
        intro={
          join
            ? `You are invited as ${link.data.email_address}.`
            : `Choose a new password for ${link.data.email_address}.`
        }
      >
        <LinkForm token={token} join={join} />
      </AuthPage>
    );
  }
  const why =
    link.error instanceof ApiError && link.error.said
      ? link.error.said
      : "This link doesn't work.";
  return (
    <AuthPage
      version={opening.data.version}
      title="This link doesn't work"
      intro="It may be used already, or expired."
    >
      <Alert tone="bad">
        <p>{why}</p>
      </Alert>
      <p className="text-center text-sm">
        <Link href="/sign-in" className="text-accent hover:underline">
          Go to sign in
        </Link>
      </p>
    </AuthPage>
  );
};

const LinkForm = ({ token, join }: { token: string; join: boolean }) => {
  const accept = useMutation({
    mutationFn: (form: FormData) => acceptLink(token, form),
    meta: { signingIn: true },
    onSuccess: () => startOver("/")
  });
  const { error, errors } = problemsOf(accept.error);
  return (
    <>
      {error && (
        <Alert tone="bad">
          <p>{error}</p>
        </Alert>
      )}
      <AuthCard label={join ? "Create account" : "New password"}>
        <form
          onSubmit={onSubmit((fields, form) =>
            accept.mutate(fields, {
              onError: () => clear(form, "password")
            })
          )}
        >
          <Fields>
            <ErrorSummary errors={errors} labels={labels} />
            {join && (
              <Field label="Name (optional)" name="name" errors={errors}>
                <input type="text" name="name" id="name" autoComplete="name" />
              </Field>
            )}
            <Field
              label="Password"
              hint="12–72 characters. A passphrase works well."
              name="password"
              errors={errors}
            >
              <input
                type="password"
                name="password"
                id="password"
                required
                autoComplete="new-password"
                minLength={12}
                maxLength={72}
              />
            </Field>
            <Button
              type="submit"
              variant="primary"
              block
              disabled={accept.isPending || accept.isSuccess}
            >
              {join ? "Create account" : "Save password"}
            </Button>
          </Fields>
        </form>
      </AuthCard>
    </>
  );
};
