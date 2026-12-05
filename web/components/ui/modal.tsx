"use client";

import { useCallback, useEffect, useId, useRef, useState } from "react";
import { IconButton } from "@/components/ui/icon-button";
import { cx } from "@/lib/cx";
import { play, settle } from "@/lib/motion";

// Modal is a dialog over the page, on a native <dialog> opened with
// showModal(): the browser keeps focus inside it, makes the page behind it
// inert, and closes it on Escape; a click on the backdrop closes it too.
// Its children exist only while it is open (and while it plays its way
// out), so whatever was typed into it is gone once it closes. Opening moves
// focus to the element marked data-autofocus (else the browser's first
// pick); closing, by Escape, the backdrop or open turning false, hands focus
// back to what had it before. It settles in and drops
// away (lib/motion.ts); its backdrop fades with it (app.css). A side one is
// a panel the height of the screen at its end edge, sliding in and out, with
// a close button of its own.
export const Modal = ({
  open,
  onClose,
  title,
  description,
  busy = false,
  side = false,
  children
}: {
  open: boolean;
  // Called once the dialog has closed, however it closed.
  onClose: () => void;
  title: React.ReactNode;
  // A sentence under the title; it is the dialog's description.
  description?: React.ReactNode;
  // While true, neither Escape nor the backdrop closes the dialog (a save is
  // in flight and its result needs somewhere to show).
  busy?: boolean;
  // A panel at the end edge in place of a box in the middle.
  side?: boolean;
  children: React.ReactNode;
}) => {
  const pose = side ? "sheet" : "dialog";
  const dialog = useRef<HTMLDialogElement>(null);
  const opener = useRef<HTMLElement | null>(null);
  const latest = useRef(onClose);
  latest.current = onClose;
  const busyNow = useRef(busy);
  busyNow.current = busy;
  const titleId = useId();
  const descriptionId = useId();
  // The children stay while the dialog plays its way out.
  const [present, setPresent] = useState(open);
  if (open && !present) setPresent(true);

  // Plays the way out, then closes; the close event does the rest.
  const dismiss = useCallback(async () => {
    const el = dialog.current;
    if (!el?.open || el.dataset.closing !== undefined) return;
    el.dataset.closing = "";
    await play(el, pose, false);
    // Opened again while it was on its way out: it stays.
    if (el.dataset.closing !== undefined) el.close();
  }, [pose]);

  useEffect(() => {
    const el = dialog.current;
    if (!el) return;
    if (open && el.dataset.closing !== undefined) {
      delete el.dataset.closing;
      play(el, pose, true);
    } else if (open && !el.open) {
      opener.current =
        document.activeElement instanceof HTMLElement
          ? document.activeElement
          : null;
      el.showModal();
      el.querySelector<HTMLElement>("[data-autofocus]")?.focus();
      play(el, pose, true);
    } else if (!open && el.open) {
      dismiss();
    }
  }, [open, dismiss, pose]);

  useEffect(() => {
    const el = dialog.current;
    if (!el) return;
    const closed = () => {
      delete el.dataset.closing;
      settle(el);
      setPresent(false);
      opener.current?.focus();
      opener.current = null;
      latest.current();
    };
    // Escape plays the way out first. If the browser won't wait (a cancel it
    // doesn't let a page stop), the dialog just closes.
    const cancel = (e: Event) => {
      e.preventDefault();
      if (!busyNow.current) dismiss();
    };
    // A click on the backdrop lands on the dialog itself, outside its box.
    // It closes only when the press began there too, so a text selection
    // dragged out of the dialog doesn't.
    const onBackdrop = (e: MouseEvent) => {
      if (e.target !== el) return false;
      const box = el.getBoundingClientRect();
      return (
        e.clientX < box.left ||
        e.clientX > box.right ||
        e.clientY < box.top ||
        e.clientY > box.bottom
      );
    };
    let pressed = false;
    const press = (e: PointerEvent) => {
      pressed = onBackdrop(e);
    };
    const click = (e: MouseEvent) => {
      if (pressed && onBackdrop(e) && !busyNow.current) dismiss();
      pressed = false;
    };
    el.addEventListener("close", closed);
    el.addEventListener("cancel", cancel);
    el.addEventListener("pointerdown", press);
    el.addEventListener("click", click);
    return () => {
      el.removeEventListener("close", closed);
      el.removeEventListener("cancel", cancel);
      el.removeEventListener("pointerdown", press);
      el.removeEventListener("click", click);
    };
  }, [dismiss]);

  return (
    <dialog
      ref={dialog}
      aria-labelledby={titleId}
      aria-describedby={description ? descriptionId : undefined}
      className={cx(
        "bg-canvas p-0 text-ink shadow-lg backdrop:bg-backdrop",
        side
          ? "ms-auto me-0 my-0 h-dvh max-h-dvh w-full max-w-lg overflow-y-auto border-0 border-s border-line"
          : "m-auto w-[calc(100%-2rem)] max-w-md rounded-card border border-line"
      )}
    >
      {present && (
        <div className={cx("flex flex-col gap-4", side ? "p-6" : "p-5")}>
          <div className="flex flex-col gap-1">
            <div className="flex items-start justify-between gap-2">
              <h2 id={titleId} className="text-base font-medium">
                {title}
              </h2>
              {side && (
                <IconButton
                  icon="close"
                  label="Close"
                  className="-me-2 -mt-1.5"
                  onClick={() => {
                    if (!busy) dismiss();
                  }}
                />
              )}
            </div>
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
