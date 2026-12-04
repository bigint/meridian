"use client";

import { useCallback, useEffect, useRef, useState } from "react";

// useCopy copies text to the clipboard and says so for a moment: copied is
// true for `hold` ms after a copy. A second copy starts the moment over, and
// nothing is set once the component is gone. copy resolves false when the
// browser refused (no permission, or not a secure page).
export const useCopy = (hold = 1500) => {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);

  useEffect(() => () => clearTimeout(timer.current), []);

  const copy = useCallback(
    async (text: string): Promise<boolean> => {
      try {
        await navigator.clipboard.writeText(text);
      } catch {
        return false;
      }
      clearTimeout(timer.current);
      setCopied(true);
      timer.current = setTimeout(() => setCopied(false), hold);
      return true;
    },
    [hold]
  );

  return { copied, copy };
};
