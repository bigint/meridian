"use client";

import { AnimatePresence, motion } from "motion/react";
import { useId, useState } from "react";
import { Icon } from "@/components/icon";
import { type PoseName, usePose, useRevealVariants } from "@/lib/motion";

// Reveal is a block that opens in place, under what asked for it (a confirm
// under its button, a form under its card): it grows open and folds shut.
// Its children exist only while it shows. className is layout only; a gap
// above it belongs inside (pt-*), so the space grows with it.
export const Reveal = ({
  show,
  className,
  children
}: {
  show: boolean;
  className?: string;
  children: React.ReactNode;
}) => {
  const variants = useRevealVariants();
  return (
    <AnimatePresence initial={false}>
      {show && (
        <motion.div
          key="reveal"
          variants={variants}
          initial="closed"
          animate="open"
          exit="closed"
          className={className}
        >
          {children}
        </motion.div>
      )}
    </AnimatePresence>
  );
};

// Appear is something that floats over the page while it's wanted (a "new
// rows" button): it comes and goes in a pose, rising by default. className
// places it.
export const Appear = ({
  show,
  pose = "rise",
  className,
  children
}: {
  show: boolean;
  pose?: PoseName;
  className?: string;
  children: React.ReactNode;
}) => {
  const props = usePose(pose);
  return (
    <AnimatePresence initial={false}>
      {show && (
        <motion.div key="appear" {...props} className={className}>
          {children}
        </motion.div>
      )}
    </AnimatePresence>
  );
};

// Disclosure is a quiet toggle ("Filters") over a body that folds open and
// shut. The body stays in the page while shut (a form inside keeps what was
// typed) but is inert. open is only where it starts.
export const Disclosure = ({
  summary,
  open: initial = false,
  children
}: {
  summary: string;
  open?: boolean;
  children: React.ReactNode;
}) => {
  const [open, setOpen] = useState(initial);
  const variants = useRevealVariants();
  const id = useId();
  return (
    <div>
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen((was) => !was)}
        className="group inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-xs font-medium text-ink-muted select-none hover:text-ink"
      >
        <Icon
          name="chevron"
          className="size-3.5 -rotate-90 transition-transform duration-150 group-aria-expanded:rotate-0 motion-reduce:transition-none"
        />
        {summary}
      </button>
      <motion.div
        id={id}
        variants={variants}
        initial={false}
        animate={open ? "open" : "closed"}
        inert={!open}
      >
        <div className="pt-3">{children}</div>
      </motion.div>
    </div>
  );
};
