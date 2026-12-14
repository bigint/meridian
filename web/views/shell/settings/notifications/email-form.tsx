import { useRef, useState } from "react";
import { ConfirmButton } from "@/components/confirm-button";
import { FormProblems } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { noManager } from "@/components/integrations/parts";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { field, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import type { EmailChannel } from "@/lib/api/types";
import { removeChannel, saveEmailChannel, testEmailChannel } from "../changes";

const fields = ["host", "port", "username", "password", "from_address"];

type Settings = {
  host: string;
  port: number;
  username: string;
  from_address: string;
};

const settingsOf = (form: FormData): Settings => {
  return {
    host: field(form, "host").trim(),
    port: Number(field(form, "port")),
    username: field(form, "username").trim(),
    from_address: field(form, "from_address").trim()
  };
};

export const EmailForm = ({
  email,
  onClose
}: {
  email: EmailChannel | null;
  onClose: () => void;
}) => {
  const form = useRef<HTMLFormElement>(null);
  // The password never rides in mutation variables (React Query keeps those): run reads it from its input.
  const password = useRef<HTMLInputElement>(null);
  // Save shows once a test email went out with what the form holds now; a change hides it again.
  const [tested, setTested] = useState(false);
  const test = useAction({
    run: (input: Settings) =>
      testEmailChannel({ ...input, password: password.current?.value ?? "" })
  });
  const save = useAction({
    run: async (input: Settings) => {
      const typed = password.current;
      try {
        await saveEmailChannel({ ...input, password: typed?.value ?? "" });
      } finally {
        if (typed) typed.value = "";
      }
    },
    done: () => ({ notice: "Email saved. Invites go out by email." })
  });
  const remove = useAction({
    run: () => removeChannel("email"),
    alert: true,
    done: () => ({ notice: "Email removed. Meridian sends no email." })
  });
  const runTest = () => {
    if (!form.current?.reportValidity()) return;
    save.reset();
    test.mutate(settingsOf(new FormData(form.current)), {
      onSuccess: () => setTested(true)
    });
  };
  const busy = test.isPending || save.isPending || remove.isPending;
  const error = save.error ?? test.error;
  const state = problemsOf(error);
  return (
    // POST, so an early submit never puts the password in the URL.
    <form
      ref={form}
      method="post"
      className="flex flex-col gap-4"
      onInput={() => {
        setTested(false);
        test.reset();
      }}
      onSubmit={onSubmit((fields) => {
        if (!tested) {
          runTest();
          return;
        }
        save.mutate(settingsOf(fields), { onSuccess: onClose });
      })}
    >
      <FormProblems
        title={save.error ? "Not saved." : "The test didn't go."}
        error={error}
        fields={fields}
      />
      <div className="grid gap-4 sm:grid-cols-[1fr_7rem]">
        <Field label="SMTP host" name="host" errors={state.errors}>
          <input
            type="text"
            name="host"
            id="host"
            required
            placeholder="smtp.example.com"
            spellCheck={false}
            className="max-w-none"
            defaultValue={email?.host ?? ""}
            data-autofocus=""
          />
        </Field>
        <Field label="Port" name="port" errors={state.errors}>
          <input
            type="number"
            name="port"
            id="port"
            required
            min={1}
            max={65535}
            className="max-w-none"
            defaultValue={email?.port ?? 587}
          />
        </Field>
      </div>
      <p className="-mt-2 text-xs text-ink-muted">
        Port 465 is TLS from the start; any other port must offer STARTTLS.
      </p>
      <Field
        label="Username"
        hint="Leave empty if the server takes email without signing in."
        name="username"
        errors={state.errors}
      >
        <input
          type="text"
          name="username"
          id="username"
          autoComplete="off"
          spellCheck={false}
          className="max-w-none"
          defaultValue={email?.username ?? ""}
          {...noManager}
        />
      </Field>
      <Field
        label="Password"
        hint={
          email?.password_set
            ? "Sealed. Leave empty to keep it."
            : "Sealed and never shown again."
        }
        name="password"
        errors={state.errors}
      >
        <input
          ref={password}
          type="password"
          name="password"
          id="password"
          autoComplete="off"
          className="max-w-none"
          {...noManager}
        />
      </Field>
      <Field
        label="From"
        hint="Who the email comes from."
        name="from_address"
        errors={state.errors}
      >
        <input
          type="text"
          name="from_address"
          id="from_address"
          required
          placeholder="Meridian <meridian@example.com>"
          spellCheck={false}
          className="max-w-none"
          defaultValue={email?.from_address ?? ""}
        />
      </Field>
      {tested && test.data && (
        <p className="flex items-center gap-1.5 text-xs text-ok" role="status">
          <Icon name="check" />
          Test email sent to {test.data.to}. Got it? Save.
        </p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {email && (
          <ConfirmButton
            message="Remove email?"
            detail="Meridian sends no email until it's set again. Invite links still work: send them yourself."
            variant="danger"
            size="small"
            disabled={busy}
            onConfirm={() => remove.mutate(undefined, { onSuccess: onClose })}
          >
            Remove
          </ConfirmButton>
        )}
        <span className="ms-auto flex gap-2">
          <Button
            type="button"
            variant="plain"
            size="small"
            disabled={busy}
            onClick={onClose}
          >
            Cancel
          </Button>
          {tested ? (
            <>
              <Button
                type="button"
                variant="plain"
                size="small"
                disabled={busy}
                onClick={runTest}
              >
                {test.isPending && (
                  <Icon name="spinner" className="motion-safe:animate-spin" />
                )}
                Test again
              </Button>
              <Button
                type="submit"
                variant="primary"
                size="small"
                disabled={busy}
              >
                {save.isPending && (
                  <Icon name="spinner" className="motion-safe:animate-spin" />
                )}
                Save
              </Button>
            </>
          ) : (
            <Button
              type="submit"
              variant="primary"
              size="small"
              disabled={busy}
            >
              {test.isPending && (
                <Icon name="spinner" className="motion-safe:animate-spin" />
              )}
              Send test email
            </Button>
          )}
        </span>
      </div>
    </form>
  );
};
