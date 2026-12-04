"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { type PoseName, play, settle } from "@/lib/motion";

// usePopover runs a popover="manual" element (a menu, the phone drawer) that
// comes and goes in a pose (lib/motion.ts). It closes on Escape, on a press
// outside it, or on close(), playing its way out first: a manual popover,
// since the browser's own light dismiss hides at once, with no time for
// that. Hiding hands focus back to what had it, as any popover does. A press
// on trigger, what opens it, isn't outside: the trigger's own toggle
// decides.
export const usePopover = <T extends HTMLElement>(
  pose: PoseName,
  trigger?: React.RefObject<HTMLElement | null>
) => {
  const ref = useRef<T>(null);
  const [open, setOpen] = useState(false);

  const close = useCallback(async () => {
    const el = ref.current;
    if (!el?.matches(":popover-open") || el.dataset.closing !== undefined)
      return;
    el.dataset.closing = "";
    await play(el, pose, false);
    // Opened again while it was on its way out: it stays.
    if (el.dataset.closing === undefined) return;
    delete el.dataset.closing;
    el.hidePopover();
  }, [pose]);

  const show = useCallback(() => {
    const el = ref.current;
    if (!el) return;
    if (el.dataset.closing !== undefined) {
      delete el.dataset.closing;
      play(el, pose, true);
    } else if (!el.matches(":popover-open")) {
      el.showPopover();
    }
  }, [pose]);

  const toggle = useCallback(() => {
    const el = ref.current;
    if (el?.matches(":popover-open") && el.dataset.closing === undefined)
      close();
    else show();
  }, [close, show]);

  // However it opens (show(), or a popovertarget button), it plays its way
  // in; once hidden, its look goes back to its classes.
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const before = (event: Event) => {
      if ((event as ToggleEvent).newState === "open") play(el, pose, true);
    };
    const toggled = (event: Event) => {
      const now = (event as ToggleEvent).newState === "open";
      if (!now) settle(el);
      setOpen(now);
    };
    el.addEventListener("beforetoggle", before);
    el.addEventListener("toggle", toggled);
    return () => {
      el.removeEventListener("beforetoggle", before);
      el.removeEventListener("toggle", toggled);
    };
  }, [pose]);

  // Light dismiss, while it is open. A press on its ::backdrop lands on the
  // popover itself, so that one counts as outside when it falls outside the
  // box.
  useEffect(() => {
    const el = ref.current;
    if (!open || !el) return;
    const key = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented) close();
    };
    const down = (event: PointerEvent) => {
      const target = event.target as Node;
      if (trigger?.current?.contains(target)) return;
      if (target !== el && el.contains(target)) return;
      if (target === el) {
        const box = el.getBoundingClientRect();
        const inside =
          event.clientX >= box.left &&
          event.clientX <= box.right &&
          event.clientY >= box.top &&
          event.clientY <= box.bottom;
        if (inside) return;
      }
      close();
    };
    document.addEventListener("keydown", key);
    document.addEventListener("pointerdown", down);
    return () => {
      document.removeEventListener("keydown", key);
      document.removeEventListener("pointerdown", down);
    };
  }, [open, close, trigger]);

  return { ref, open, show, close, toggle };
};
