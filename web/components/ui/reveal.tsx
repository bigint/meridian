import { AnimatePresence, motion } from "motion/react";
import { usePose, useRevealVariants } from "@/lib/motion";

// Reveal is a block that opens in place, under what asked for it (a confirm
// under its button, a form under its card): it grows open and folds shut.
// Its children exist only while it shows. A gap above it belongs inside
// (pt-*), so the space grows with it.
export const Reveal = ({
  show,
  children
}: {
  show: boolean;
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
        >
          {children}
        </motion.div>
      )}
    </AnimatePresence>
  );
};

// Appear is something that floats over the page while it's wanted (a "new
// rows" button): it rises into place and sinks away. className places it.
export const Appear = ({
  show,
  className,
  children
}: {
  show: boolean;
  className?: string;
  children: React.ReactNode;
}) => {
  const props = usePose("rise");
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
