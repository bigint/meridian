import { useEffect, useRef } from "react";

// useEscape calls close when Escape is pressed while the inline confirm
// that uses it is open. It leaves a key an overlay above it already handled,
// and marks its own, so nested overlays don't both close.
export const useEscape = (close: () => void): void => {
  const latest = useRef(close);
  latest.current = close;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.key !== "Escape") return;
      e.preventDefault();
      latest.current();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);
};
