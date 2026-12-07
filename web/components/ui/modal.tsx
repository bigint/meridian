import { useCallback, useEffect, useId, useRef, useState } from "react";
import { IconButton } from "@/components/ui/icon-button";
import { cx } from "@/lib/cx";
import { play, settle } from "@/lib/motion";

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
  onClose: () => void;
  title: React.ReactNode;
  description?: React.ReactNode;
  busy?: boolean;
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
  const [present, setPresent] = useState(open);
  if (open && !present) setPresent(true);

  const dismiss = useCallback(async () => {
    const el = dialog.current;
    if (!el?.open || el.dataset.closing !== undefined) return;
    el.dataset.closing = "";
    await play(el, pose, false);
    // Opened again on its way out: it stays.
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
    // If the browser won't wait (a cancel it can't stop), the dialog just closes.
    const cancel = (e: Event) => {
      e.preventDefault();
      if (!busyNow.current) dismiss();
    };
    // Close only when the press began on the backdrop too, so a dragged text selection doesn't.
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
