"use client";

import { Toaster as Sonner } from "sonner";
import { Icon } from "@/components/icon";

// Toaster shows what a change said (lib/api/action.ts) at the bottom end of
// the screen: a notice, or why a button's change failed. It stays across
// page changes, so a change that opens another page says so there. Sonner
// draws no look of its own: these classes take the app's colours, which
// follow the theme. Its list is the live region screen readers hear.
export const Toaster = () => {
  return (
    <Sonner
      position="bottom-right"
      icons={{
        success: <Icon name="check" className="size-4 text-ok" />,
        error: <Icon name="bad" className="size-4 text-bad" />
      }}
      toastOptions={{
        unstyled: true,
        classNames: {
          toast:
            "flex w-(--width) items-start gap-2.5 rounded-card border border-line bg-canvas px-3.5 py-3 text-sm text-ink shadow-lg",
          error: "border-bad-line",
          icon: "mt-0.5 flex shrink-0",
          content: "min-w-0 flex-1 break-words"
        }
      }}
    />
  );
};
