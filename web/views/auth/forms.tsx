import { useMutation, useQuery } from "@tanstack/react-query";
import { Navigate } from "@tanstack/react-router";
import { AuthCard, AuthPage, Steps } from "@/components/auth/auth-page";
import { ErrorSummary } from "@/components/form-errors";
import { Pending } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, Fields } from "@/components/ui/field";
import { clear, onSubmit, problemsOf } from "@/lib/api/action";
import { isStatus } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import { startOver } from "@/lib/api/query-client";
import { useSearchParams } from "@/lib/navigation";
import { safeReturnTo } from "@/lib/return-to";
import { firstRun, signIn } from "./changes";

// The labels that start a field's error message: "Password is too short".
const labels: Record<string, string> = {
  setup_code: "Setup code",
  name: "Name",
  email_address: "Email address",
  password: "Password"
};

// The sign-in page. While first run is open there is no one to sign in, so
// it goes there instead.
export const SignIn = () => {
  const opening = useQuery(queries.firstRun());
  const returnTo = safeReturnTo(useSearchParams().get("return_to"));
  if (opening.data?.open) return <Navigate to="/setup" replace />;
  if (!opening.data) return <Pending queries={[opening]} />;
  return (
    <AuthPage
      version={opening.data.version}
      title="Sign in to Meridian"
      intro="Deploys, servers and traffic for this fleet."
    >
      <SignInForm returnTo={returnTo} />
    </AuthPage>
  );
};

const SignInForm = ({ returnTo }: { returnTo: string }) => {
  const session = useMutation({
    mutationFn: signIn,
    meta: { signingIn: true },
    onSuccess: () => startOver(returnTo)
  });
  const { error } = problemsOf(session.error);
  return (
    <>
      {error && (
        <div id="sign-in-error">
          <Alert tone="bad">
            <p>{error}</p>
          </Alert>
        </div>
      )}
      <AuthCard label="Sign in">
        <form
          onSubmit={onSubmit((fields, form) =>
            session.mutate(fields, {
              onError: () => {
                clear(form, "password");
                const password = form.elements.namedItem("password");
                if (password instanceof HTMLInputElement) password.focus();
              }
            })
          )}
        >
          <Fields>
            <Field label="Email" name="email_address">
              <input
                type="email"
                name="email_address"
                id="email_address"
                required
                autoComplete="username"
              />
            </Field>
            <Field label="Password" name="password">
              <input
                type="password"
                name="password"
                id="password"
                required
                autoComplete="current-password"
                aria-invalid={error ? true : undefined}
                aria-describedby={error ? "sign-in-error" : undefined}
                maxLength={72}
              />
            </Field>
            <Button
              type="submit"
              variant="primary"
              block
              disabled={session.isPending || session.isSuccess}
            >
              Sign in
            </Button>
          </Fields>
        </form>
      </AuthCard>
    </>
  );
};

// The first-run page: it makes the one account, once. When there is one
// already, it goes to Overview.
export const FirstRun = () => {
  const opening = useQuery(queries.firstRun());
  if (opening.data && !opening.data.open) return <Navigate to="/" replace />;
  if (!opening.data) return <Pending queries={[opening]} />;
  return (
    <AuthPage
      wide
      version={opening.data.version}
      title="Welcome to Meridian"
      intro="This is the one account that runs this fleet. It can add servers, deploy services and change every setting, so keep its password somewhere safe."
    >
      <Steps current={0} />
      <FirstRunForm />
    </AuthPage>
  );
};

const FirstRunForm = () => {
  const create = useMutation({
    mutationFn: firstRun,
    meta: { signingIn: true },
    // Overview, where the getting-started steps go on.
    onSuccess: () => startOver("/"),
    // 409: someone else got there first, and first run is closed.
    onError: (error) => {
      if (isStatus(error, 409)) startOver("/");
    }
  });
  const { error, errors } = problemsOf(create.error);
  return (
    <>
      {error && (
        <Alert tone="bad">
          <p>{error}</p>
        </Alert>
      )}
      <AuthCard label="Create account">
        <form
          onSubmit={onSubmit((fields, form) =>
            // The setup code and the password are never left in the form.
            create.mutate(fields, {
              onError: () => clear(form, "setup_code", "password")
            })
          )}
        >
          <Fields>
            <ErrorSummary errors={errors} labels={labels} />
            <Field
              label="Setup code"
              hint={
                <>
                  It proves you run this server. Print it on the server with{" "}
                  <code>docker exec meridian meridian setup-code</code>
                </>
              }
              name="setup_code"
              errors={errors}
            >
              <input
                type="text"
                name="setup_code"
                id="setup_code"
                required
                autoComplete="off"
                spellCheck={false}
                className="font-mono"
              />
            </Field>
            <Field label="Name (optional)" name="name" errors={errors}>
              <input type="text" name="name" id="name" />
            </Field>
            <Field label="Email" name="email_address" errors={errors}>
              <input
                type="email"
                name="email_address"
                id="email_address"
                required
                autoComplete="username"
              />
            </Field>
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
              disabled={create.isPending || create.isSuccess}
            >
              Create account
            </Button>
          </Fields>
        </form>
      </AuthCard>
    </>
  );
};
