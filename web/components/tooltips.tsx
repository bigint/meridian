"use client";

import { usePathname } from "next/navigation";
import { useEffect, useRef } from "react";

const DELAY = 400; // ms of hovering before a tooltip shows
const WARM = 300; // ms after one hides in which the next shows at once
const GAP = 6; // px between the tooltip and what it describes
const GUTTER = 8; // px kept clear of the viewport's edges

type Trigger = HTMLElement | SVGElement;
type Point = { x: number; y: number };

// One tooltip for the whole page: any element with data-tooltip="text" gets it
// on hover and on keyboard focus. It is a popover, so it sits in the top layer
// and no scrolling container clips it. CSS can switch an element's tooltip off
// with --tooltip: off, where its text is already on screen, and put it beside
// the element with --tooltip-side: right.
export const Tooltips = () => {
  const tip = useRef<HTMLDivElement>(null);
  const pathname = usePathname();

  // Starting over on each navigation hides a tooltip for a page that is gone.
  // biome-ignore lint/correctness/useExhaustiveDependencies: a new pathname is what starts it over
  useEffect(() => {
    const el = tip.current;
    if (!el) return;

    let trigger: Trigger | null = null;
    let pending: Trigger | null = null;
    let point: Point | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let observer: MutationObserver | undefined;
    let hiddenAt = -Infinity;

    const triggerFor = (event: Event): Trigger | null => {
      const target = event.target;
      if (!(target instanceof Element)) return null;
      const found = target.closest("[data-tooltip]") as Trigger | null;
      if (!found?.dataset.tooltip) return null;
      if (
        getComputedStyle(found).getPropertyValue("--tooltip").trim() === "off"
      )
        return null;
      return found;
    };

    // Screen readers hear the tooltip as a description, unless the element's
    // name already says it.
    const describe = (on: Trigger, add: boolean) => {
      const tooltip = on.dataset.tooltip ?? "";
      if (add && on.getAttribute("aria-label")?.includes(tooltip)) return;
      const ids = (on.getAttribute("aria-describedby") ?? "")
        .split(" ")
        .filter((id) => id && id !== el.id);
      if (add) ids.push(el.id);
      if (ids.length) on.setAttribute("aria-describedby", ids.join(" "));
      else on.removeAttribute("aria-describedby");
    };

    // Above what it describes, or below when there is no room (or to its
    // right, if CSS asks); never past an edge.
    const place = () => {
      if (!trigger) return;
      const anchor = point
        ? { left: point.x, right: point.x, top: point.y, bottom: point.y }
        : trigger.getBoundingClientRect();
      const { width, height } = el.getBoundingClientRect();
      const clamp = (value: number, size: number, room: number) =>
        Math.min(Math.max(value, GUTTER), room - GUTTER - size);
      let left: number;
      let top: number;

      if (
        getComputedStyle(trigger).getPropertyValue("--tooltip-side").trim() ===
        "right"
      ) {
        left = anchor.right + GAP;
        top = (anchor.top + anchor.bottom) / 2 - height / 2;
      } else {
        left = (anchor.left + anchor.right) / 2 - width / 2;
        top = anchor.top - GAP - height;
        if (top < GUTTER) top = anchor.bottom + GAP;
      }

      el.style.setProperty(
        "left",
        `${Math.round(clamp(left, width, window.innerWidth))}px`
      );
      el.style.setProperty(
        "top",
        `${Math.round(clamp(top, height, window.innerHeight))}px`
      );
    };

    const hide = () => {
      clearTimeout(timer);
      pending = null;
      if (!trigger) return;
      observer?.disconnect();
      describe(trigger, false);
      trigger = null;
      hiddenAt = performance.now();
      if (el.matches(":popover-open")) el.hidePopover();
    };

    // Follows what the tooltip describes: its new text and place, or away
    // when it's gone.
    const refresh = () => {
      if (!trigger) return;
      if (!trigger.isConnected || !trigger.dataset.tooltip) return hide();
      el.textContent = trigger.dataset.tooltip;
      place();
    };

    const show = (next: Trigger, at: Point | null = null) => {
      pending = null;
      if (!next.isConnected) return;
      el.textContent = next.dataset.tooltip ?? "";
      el.showPopover();
      trigger = next;
      point = at;
      place();
      describe(next, true);
      // Toggles change their text while it is showing.
      observer = new MutationObserver(refresh);
      observer.observe(next, { attributeFilter: ["data-tooltip"] });
    };

    const enter = (event: PointerEvent) => {
      if (event.pointerType === "touch") return;
      const next = triggerFor(event);
      if (!next || next === trigger || next === pending) return;
      hide();
      const at =
        next instanceof SVGElement
          ? { x: event.clientX, y: event.clientY }
          : null;
      const warm = performance.now() - hiddenAt < WARM;
      timer = setTimeout(() => show(next, at), warm ? 0 : DELAY);
      pending = next;
    };

    const leave = (event: PointerEvent) => {
      const current = pending ?? trigger;
      const to = event.relatedTarget;
      if (
        current?.contains(event.target as Node) &&
        !(to instanceof Node && current.contains(to))
      )
        hide();
    };

    const focus = (event: FocusEvent) => {
      const next = triggerFor(event);
      if (next && (event.target as Element).matches(":focus-visible")) {
        hide();
        show(next);
      }
    };

    const blur = (event: FocusEvent) => {
      if (trigger?.contains(event.target as Node)) hide();
    };

    const key = (event: KeyboardEvent) => {
      if (event.key === "Escape") hide();
    };

    // One still waiting measures where it is when it shows.
    const scroll = () => {
      if (trigger) hide();
    };

    const listeners: [string, EventListener, AddEventListenerOptions?][] = [
      ["pointerover", enter as EventListener],
      ["pointerout", leave as EventListener],
      ["focusin", focus as EventListener],
      ["focusout", blur as EventListener],
      ["pointerdown", hide],
      ["keydown", key as EventListener],
      ["scroll", scroll, { capture: true, passive: true }]
    ];
    for (const [name, listener, options] of listeners)
      document.addEventListener(name, listener, options);

    return () => {
      hide();
      for (const [name, listener, options] of listeners)
        document.removeEventListener(name, listener, options);
    };
  }, [pathname]);

  return (
    <div
      ref={tip}
      id="tooltip"
      className="pointer-events-none fixed max-w-80 rounded-sm bg-ink px-2 py-1 text-xs leading-snug font-medium wrap-anywhere text-canvas opacity-0 shadow-lg transition-opacity duration-100 ease-out open:opacity-100 motion-reduce:transition-none open:starting:opacity-0"
      popover="manual"
      role="tooltip"
    />
  );
};
