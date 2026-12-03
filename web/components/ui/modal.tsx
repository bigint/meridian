"use client";

import { useEffect, useId, useRef } from "react";

// Modal is a dialog over the page, on a native <dialog> opened with
// showModal(): the browser keeps focus inside it, makes the page behind it
// inert, and closes it on Escape. Its children exist only while it is open,
// so whatever was typed into it is gone once it closes. Opening moves focus
// to the element marked data-autofocus (else the browser's first pick);
// closing, by Escape or by open turning false, hands focus back to what had
// it before.
export const Modal = ({
  open,
  onClose,
  title,
  description,
  busy = false,
  children
}: {
  open: boolean;
  // Called once the dialog has closed, however it closed.
  onClose: () => void;
  title: React.ReactNode;
  // A sentence under the title; it is the dialog's description.
  description?: React.ReactNode;
  // While true, Escape does not close the dialog (a save is in flight and
  // its result needs somewhere to show).
  busy?: boolean;
  children: React.ReactNode;
}) => {
  const dialog = useRef<HTMLDialogElement>(null);
  const opener = useRef<HTMLElement | null>(null);
  const latest = useRef(onClose);
  latest.current = onClose;
  const busyNow = useRef(busy);
  busyNow.current = busy;
  const titleId = useId();
  const descriptionId = useId();

  useEffect(() => {
    const el = dialog.current;
    if (!el) return;
    if (open && !el.open) {
      opener.current =
        document.activeElement instanceof HTMLElement
          ? document.activeElement
          : null;
      el.showModal();
      el.querySelector<HTMLElement>("[data-autofocus]")?.focus();
    } else if (!open && el.open) {
      el.close();
    }
  }, [open]);

  useEffect(() => {
    const el = dialog.current;
    if (!el) return;
    const closed = () => {
      opener.current?.focus();
      opener.current = null;
      latest.current();
    };
    const cancel = (e: Event) => {
      if (busyNow.current) e.preventDefault();
    };
    el.addEventListener("close", closed);
    el.addEventListener("cancel", cancel);
    return () => {
      el.removeEventListener("close", closed);
      el.removeEventListener("cancel", cancel);
    };
  }, []);

  return (
    <dialog
      ref={dialog}
      aria-labelledby={titleId}
      aria-describedby={description ? descriptionId : undefined}
      className="m-auto w-[calc(100%-2rem)] max-w-md rounded-lg border border-line bg-canvas p-0 text-ink shadow-lg backdrop:bg-backdrop"
    >
      {open && (
        <div className="flex flex-col gap-4 p-5">
          <div className="flex flex-col gap-1">
            <h2 id={titleId} className="text-base font-medium">
              {title}
            </h2>
            {description && (
              <p id={descriptionId} className="text-xs text-ink-muted">
                {description}
              </p>
            )}
          </div>
          {children}
        </div>
      )}
    </dialog>
  );
};
