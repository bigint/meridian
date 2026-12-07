import { useLayoutEffect, useRef, useState } from "react";

type Pose = { hidden: Keyframe; shown: Keyframe; in: number; out: number };

const poses = {
  menu: {
    hidden: { opacity: 0, transform: "translateY(-4px) scale(0.98)" },
    shown: { opacity: 1, transform: "translateY(0px) scale(1)" },
    in: 180,
    out: 120
  },
  dialog: {
    hidden: { opacity: 0, transform: "translateY(8px) scale(0.97)" },
    shown: { opacity: 1, transform: "translateY(0px) scale(1)" },
    in: 180,
    out: 120
  },
  drawer: {
    hidden: { opacity: 1, transform: "translateX(-100%)" },
    shown: { opacity: 1, transform: "translateX(0%)" },
    in: 240,
    out: 120
  },
  sheet: {
    hidden: { opacity: 1, transform: "translateX(100%)" },
    shown: { opacity: 1, transform: "translateX(0%)" },
    in: 240,
    out: 120
  },
  rise: {
    hidden: { opacity: 0, transform: "translateY(4px)" },
    shown: { opacity: 1, transform: "translateY(0px)" },
    in: 180,
    out: 120
  },
  // Clipped only while it moves, so focus rings inside show once open.
  reveal: {
    hidden: { opacity: 0, height: "0px", overflow: "hidden" },
    shown: { opacity: 1, overflow: "hidden" },
    in: 200,
    out: 150
  }
} satisfies Record<string, Pose>;

export type PoseName = keyof typeof poses;

const ENTER = "cubic-bezier(0.16, 1, 0.3, 1)";
const LEAVE = "cubic-bezier(0.4, 0, 1, 1)";

const looks = (el: HTMLElement, name: PoseName): [Keyframe, Keyframe] => {
  const { hidden, shown } = poses[name];
  // A reveal grows to its content's height.
  const full =
    name === "reveal" ? { ...shown, height: `${el.scrollHeight}px` } : shown;
  // Reduced motion only fades.
  const reduced = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  return [reduced ? { ...full, opacity: 0 } : hidden, full];
};

// One animation per element: a new one stops the one before.
const running = new WeakMap<Element, Animation>();

// True once it has played to the end; false when a newer move stopped it.
export const play = async (
  el: HTMLElement,
  name: PoseName,
  coming: boolean
): Promise<boolean> => {
  running.get(el)?.cancel();
  const [hidden, shown] = looks(el, name);
  const animation = el.animate(
    coming ? [hidden, shown] : [shown, hidden],
    coming
      ? { duration: poses[name].in, easing: ENTER }
      : // Held at the end, so it stays out of sight until it closes or goes.
        { duration: poses[name].out, easing: LEAVE, fill: "forwards" }
  );
  running.set(el, animation);
  try {
    await animation.finished;
    return true;
  } catch {
    // Stopped by the next move: that one owns the element now.
    return false;
  }
};

export const settle = (el: HTMLElement) => {
  running.get(el)?.cancel();
  running.delete(el);
};

// Keeps it on the page while it plays its way out; `ref` goes on it. Already
// shown on the first render, it doesn't play in.
export const usePresence = <T extends HTMLElement>(
  show: boolean,
  name: PoseName
) => {
  const ref = useRef<T>(null);
  const was = useRef(show);
  const [present, setPresent] = useState(show);
  if (show && !present) setPresent(true);

  useLayoutEffect(() => {
    const el = ref.current;
    if (show === was.current || !el) return;
    was.current = show;
    if (show) play(el, name, true);
    else
      play(el, name, false).then((done) => {
        if (done) setPresent(false);
      });
  }, [show, name]);

  return { ref, present };
};
