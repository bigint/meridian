import { usePresence } from "@/lib/motion";

// A gap above it belongs inside (pt-*), so the space grows with it.
export const Reveal = ({
  show,
  children
}: {
  show: boolean;
  children: React.ReactNode;
}) => {
  const { ref, present } = usePresence<HTMLDivElement>(show, "reveal");
  return present ? <div ref={ref}>{children}</div> : null;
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
  const { ref, present } = usePresence<HTMLDivElement>(show, "rise");
  return present ? (
    <div ref={ref} className={className}>
      {children}
    </div>
  ) : null;
};
