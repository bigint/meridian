"use client";

import { animate, type Transition, useReducedMotion } from "motion/react";

// The app's motion: short, eased out, over a few pixels. Things arrive a
// little slower than they leave, and never bounce. With reduced motion
// everything only fades.

type Look = { opacity: number; transform: string };
type Pose = { hidden: Look; shown: Look };

// Transforms are whole strings, so Motion runs them on the compositor and
// the first frame is drawn the moment an animation starts.
export const poses = {
  // A menu or a list that drops from what opened it.
  menu: {
    hidden: { opacity: 0, transform: "translateY(-4px) scale(0.98)" },
    shown: { opacity: 1, transform: "translateY(0px) scale(1)" }
  },
  // A dialog that settles into the middle of the screen.
  dialog: {
    hidden: { opacity: 0, transform: "translateY(8px) scale(0.97)" },
    shown: { opacity: 1, transform: "translateY(0px) scale(1)" }
  },
  // The phone navigation, sliding in from the start edge.
  drawer: {
    hidden: { opacity: 1, transform: "translateX(-100%)" },
    shown: { opacity: 1, transform: "translateX(0%)" }
  },
  // A side panel, sliding in from the end edge.
  sheet: {
    hidden: { opacity: 1, transform: "translateX(100%)" },
    shown: { opacity: 1, transform: "translateX(0%)" }
  },
  // A notice or a floating button that rises into place.
  rise: {
    hidden: { opacity: 0, transform: "translateY(4px)" },
    shown: { opacity: 1, transform: "translateY(0px)" }
  }
} satisfies Record<string, Pose>;

export type PoseName = keyof typeof poses;

const ease = [0.16, 1, 0.3, 1] as const;
const easeIn = [0.4, 0, 1, 1] as const;

export const enter: Transition = { duration: 0.18, ease };
export const leave: Transition = { duration: 0.12, ease: easeIn };
const slide: Transition = { duration: 0.24, ease };

const transitionFor = (name: PoseName, coming: boolean): Transition =>
  coming ? (name === "drawer" || name === "sheet" ? slide : enter) : leave;

const reducedNow = () =>
  typeof window !== "undefined" &&
  window.matchMedia("(prefers-reduced-motion: reduce)").matches;

// What a pose hides to: with reduced motion, only the fade.
const hiddenOf = (name: PoseName, reduced: boolean): Look => {
  const { hidden, shown } = poses[name];
  return reduced ? { opacity: 0, transform: shown.transform } : hidden;
};

// One animation per element: a new one stops the one before.
const running = new WeakMap<Element, { stop: () => void }>();

// play moves an element that is already on screen (an open dialog, a
// popover) into or out of its pose. It resolves once the move is done, then
// hands the element's look back to its classes.
export const play = async (
  el: HTMLElement,
  name: PoseName,
  coming: boolean
): Promise<void> => {
  running.get(el)?.stop();
  const hidden = hiddenOf(name, reducedNow());
  const { shown } = poses[name];
  const [from, to] = coming ? [hidden, shown] : [shown, hidden];
  const controls = animate(
    el,
    {
      opacity: [from.opacity, to.opacity],
      transform: [from.transform, to.transform]
    },
    transitionFor(name, coming)
  );
  running.set(el, controls);
  try {
    await controls;
  } catch {
    // Stopped by the next move: that one owns the element now.
  } finally {
    if (running.get(el) === controls) {
      running.delete(el);
      if (coming) {
        el.style.removeProperty("opacity");
        el.style.removeProperty("transform");
      }
    }
  }
};

// settle clears what play left on an element that has gone away, so its
// next appearance (or its desktop layout) starts from its classes.
export const settle = (el: HTMLElement) => {
  running.get(el)?.stop();
  running.delete(el);
  el.style.removeProperty("opacity");
  el.style.removeProperty("transform");
};

// usePose gives a motion element mounted inside AnimatePresence the props to
// come in and go out in a pose.
export const usePose = (name: PoseName) => {
  const reduced = useReducedMotion() ?? false;
  const hidden = hiddenOf(name, reduced);
  return {
    initial: hidden,
    animate: { ...poses[name].shown, transition: transitionFor(name, true) },
    exit: { ...hidden, transition: transitionFor(name, false) }
  };
};

// revealVariants are a block that opens in place (a confirm under a button,
// a disclosure's body): it grows from nothing and folds back, clipped only
// while it moves, so focus rings inside it show once it is open. With
// reduced motion the height jumps and only the fade plays.
export const useRevealVariants = () => {
  const reduced = useReducedMotion() ?? false;
  const height = (t: Transition): Transition =>
    reduced ? { ...t, height: { duration: 0 } } : t;
  return {
    open: {
      opacity: 1,
      height: "auto",
      transitionEnd: { overflow: "visible" },
      transition: height({ ...enter, duration: 0.2 })
    },
    closed: {
      opacity: 0,
      height: 0,
      overflow: "hidden",
      transition: height({ ...leave, duration: 0.15 })
    }
  };
};
