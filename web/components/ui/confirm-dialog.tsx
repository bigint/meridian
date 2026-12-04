"use client";

import { useId, useState } from "react";
import { Button } from "./button";
import { Field } from "./field";
import { Modal } from "./modal";

// ConfirmDialog asks before something that stops, replaces or deletes:
// the question as its title, what follows as its description, the verb on
// the confirming button ("Delete project", never "OK"), and Cancel (or
// cancelLabel, such as "Keep changes"), which has focus, beside it. With typeToConfirm the confirming button waits
// until that name is typed, for what can't be undone (a project, a service,
// a server). It holds no form, so it may sit inside one.
export const ConfirmDialog = ({
  open,
  onCancel,
  title,
  detail,
  confirmLabel,
  cancelLabel = "Cancel",
  danger = true,
  typeToConfirm,
  onConfirm
}: {
  open: boolean;
  // Closes it: Cancel, Escape, or after a confirm.
  onCancel: () => void;
  title: React.ReactNode;
  detail?: React.ReactNode;
  confirmLabel: string;
  cancelLabel?: string;
  // The confirming button's look: danger, or primary for a safe change.
  danger?: boolean;
  typeToConfirm?: string;
  onConfirm: () => void;
}) => {
  return (
    <Modal open={open} onClose={onCancel} title={title} description={detail}>
      <Answer
        confirmLabel={confirmLabel}
        cancelLabel={cancelLabel}
        danger={danger}
        typeToConfirm={typeToConfirm}
        onCancel={onCancel}
        onConfirm={() => {
          onConfirm();
          onCancel();
        }}
      />
    </Modal>
  );
};

// The dialog's body. It exists only while the dialog is open, so the name
// typed is gone the next time it opens.
const Answer = ({
  confirmLabel,
  cancelLabel,
  danger,
  typeToConfirm,
  onCancel,
  onConfirm
}: {
  confirmLabel: string;
  cancelLabel: string;
  danger: boolean;
  typeToConfirm?: string;
  onCancel: () => void;
  onConfirm: () => void;
}) => {
  const [typed, setTyped] = useState("");
  const id = useId();
  const ready = !typeToConfirm || typed.trim() === typeToConfirm;
  return (
    <div className="flex flex-col gap-4">
      {typeToConfirm && (
        <Field
          label={
            <>
              Type <span className="font-mono text-ink">{typeToConfirm}</span>{" "}
              to confirm
            </>
          }
          name="confirm"
          htmlFor={id}
        >
          <input
            type="text"
            id={id}
            name="confirm"
            className="max-w-none font-mono"
            autoComplete="off"
            spellCheck={false}
            value={typed}
            onChange={(e) => setTyped(e.currentTarget.value)}
            onKeyDown={(e) => {
              if (e.key !== "Enter" || e.nativeEvent.isComposing) return;
              e.preventDefault();
              if (ready) onConfirm();
            }}
            data-autofocus=""
          />
        </Field>
      )}
      <div className="flex flex-wrap justify-end gap-2">
        <Button
          type="button"
          variant="plain"
          size="small"
          onClick={onCancel}
          data-autofocus={typeToConfirm ? undefined : ""}
        >
          {cancelLabel}
        </Button>
        <Button
          type="button"
          variant={danger ? "danger" : "primary"}
          size="small"
          disabled={!ready}
          onClick={onConfirm}
        >
          {confirmLabel}
        </Button>
      </div>
    </div>
  );
};
