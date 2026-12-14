import { ConfirmButton } from "@/components/confirm-button";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import type { ServiceDetail } from "@/lib/api/types";
import { useCan } from "@/lib/role";
import { removeRegistry, saveRegistry } from "../../../changes";
import { Pair } from "../section-form";

type Service = ServiceDetail;

export const Registry = ({ service }: { service: Service }) => {
  const writes = useCan("member");
  const save = useAction({
    run: (form: FormData) => saveRegistry(service.id, form),
    done: () => ({
      notice: "Saved. The next pull of the image signs in with them."
    })
  });
  const remove = useAction({
    run: () => removeRegistry(service.id),
    alert: true,
    done: () => ({ notice: "Registry credentials removed." })
  });
  const state = problemsOf(save.error);
  const signIn = service.registry;
  const username = signIn?.username;
  return (
    <Card
      as="section"
      id="registry"
      aria-labelledby="h-registry"
      className="min-w-0"
    >
      <CardHeader id="h-registry" title="Private registry">
        <span className="text-xs font-normal text-ink-muted">
          {signIn
            ? `Signs in to ${signIn.registry} as ${signIn.username}`
            : "Pulled without signing in"}
        </span>
      </CardHeader>
      {/* Keyed by what is saved, so a save or a removal shows it. */}
      <form
        key={signIn ? `${signIn.registry}/${signIn.username}` : ""}
        onSubmit={onSubmit((fields, form) =>
          save.mutate(fields, { onSuccess: () => clear(form, "password") })
        )}
        className="flex flex-col"
      >
        <fieldset disabled={!writes} className="contents">
          <div className="flex flex-col gap-4 p-4">
            {state.error && (
              <Alert tone="bad">
                <p>{state.error}</p>
              </Alert>
            )}
            <Pair>
              <Field
                label="Username"
                name="username"
                htmlFor="registry-username"
                errors={state.errors}
              >
                <input
                  type="text"
                  id="registry-username"
                  name="username"
                  autoComplete="off"
                  spellCheck={false}
                  required
                  defaultValue={username ?? ""}
                />
              </Field>
              <Field
                label="Password or token"
                hint={
                  username
                    ? "Kept sealed. Enter it again to change the credentials."
                    : "Kept sealed, and never shown again. For GHCR, a token that can read packages."
                }
                name="password"
                htmlFor="registry-password"
                errors={state.errors}
              >
                <input
                  type="password"
                  id="registry-password"
                  name="password"
                  autoComplete="new-password"
                  required
                />
              </Field>
            </Pair>
          </div>
          <CardFooter
            action={
              writes ? (
                <>
                  {username && (
                    <ConfirmButton
                      message="Remove the registry credentials?"
                      detail="The image is pulled without signing in from the next deploy on."
                      variant="plain-danger"
                      size="small"
                      disabled={remove.isPending}
                      onConfirm={() => remove.mutate()}
                    >
                      Remove
                    </ConfirmButton>
                  )}
                  <Button
                    type="submit"
                    variant="primary"
                    size="small"
                    disabled={save.isPending}
                  >
                    Save
                  </Button>
                </>
              ) : undefined
            }
          >
            Applies at once, not with the next deploy, for the image&apos;s
            registry only: an image on another is pulled without them.
          </CardFooter>
        </fieldset>
      </form>
    </Card>
  );
};
