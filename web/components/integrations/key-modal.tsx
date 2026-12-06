import { useEffect, useRef, useState } from "react";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { problemsOf, useAction } from "@/lib/api/action";
import { saveCloudflareToken } from "@/views/shell/settings/changes";
import { FormProblems, noManager } from "./parts";

// KeyForm is the modal's form: one password field for the token, checked
// with Cloudflare on Save. It exists only while the modal is open.
const KeyForm = ({
  onClose,
  onBusy
}: {
  onClose: () => void;
  onBusy: (busy: boolean) => void;
}) => {
  const input = useRef<HTMLInputElement>(null);
  // The value never rides in the mutation's variables (React Query keeps
  // those): run reads it from the input and empties the input once the
  // answer is in, success or not.
  const save = useAction({
    run: async () => {
      const field = input.current;
      try {
        await saveCloudflareToken(field?.value ?? "");
      } finally {
        if (field) field.value = "";
      }
    },
    done: () => ({ notice: "CLOUDFLARE_API_TOKEN saved." })
  });
  const state = problemsOf(save.error);
  const invalid = Boolean(state.errors?.value);
  const pending = save.isPending;
  useEffect(() => {
    onBusy(pending);
  }, [pending, onBusy]);
  return (
    // POST, so a submit before the page is ready never puts the token in the
    // address.
    <form
      method="post"
      autoComplete="off"
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate(undefined, { onSuccess: onClose });
      }}
    >
      <FormProblems title="Not saved." error={save.error} fields={["value"]} />
      <Field
        label={<span className="font-mono">CLOUDFLARE_API_TOKEN</span>}
        hint="Cloudflare API token. Meridian checks it, then seals it; it is never shown again."
        name="value"
        htmlFor="cloudflare-token"
        errors={state.errors}
      >
        <input
          ref={input}
          type="password"
          name="value"
          id="cloudflare-token"
          required
          className="max-w-none font-mono"
          placeholder="Cloudflare API token"
          {...noManager}
          autoComplete="new-password"
          spellCheck={false}
          aria-invalid={invalid || undefined}
          data-autofocus=""
        />
      </Field>
      <div className="flex flex-wrap justify-end gap-2">
        <Button
          type="button"
          variant="plain"
          size="small"
          disabled={save.isPending}
          onClick={onClose}
        >
          Cancel
        </Button>
        <Button
          type="submit"
          variant="primary"
          size="small"
          disabled={save.isPending}
        >
          {save.isPending && (
            <Icon name="spinner" className="motion-safe:animate-spin" />
          )}
          Save
        </Button>
      </div>
    </form>
  );
};

// KeyModal sets or replaces the Cloudflare token. Closing it, by Cancel,
// Escape or a save, drops what was typed.
export const KeyModal = ({
  set,
  open,
  onClose
}: {
  set: boolean;
  open: boolean;
  onClose: () => void;
}) => {
  // Cancel and Escape wait while a save runs, so a late refusal shows in the
  // form instead of vanishing with it.
  const [busy, setBusy] = useState(false);
  return (
    <Modal
      open={open}
      busy={busy}
      onClose={onClose}
      title={set ? "Replace the Cloudflare token" : "Set the Cloudflare token"}
      description="Lets Meridian make the shared tunnel and keep a DNS record for every domain you add to a service."
    >
      <KeyForm onClose={onClose} onBusy={setBusy} />
    </Modal>
  );
};
