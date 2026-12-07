import { AnimatePresence, motion } from "motion/react";
import { usePose, useRevealVariants } from "@/lib/motion";

// A gap above it belongs inside (pt-*), so the space grows with it.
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
