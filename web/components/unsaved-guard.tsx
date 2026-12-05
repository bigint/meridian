"use client";

import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";

// The link a click follows to another page of this site in this tab: not
// one opening a new tab or window, a download, or a jump within the page.
const leavingBy = (event: MouseEvent): URL | null => {
  if (
    event.defaultPrevented ||
    event.button !== 0 ||
    event.metaKey ||
    event.ctrlKey ||
    event.shiftKey ||
    event.altKey
  )
    return null;
  const link =
    event.target instanceof Element ? event.target.closest("a[href]") : null;
  if (!(link instanceof HTMLAnchorElement)) return null;
  if (link.hasAttribute("download")) return null;
  if (link.target && link.target !== "_self") return null;
  const url = new URL(link.href, window.location.href);
  if (url.origin !== window.location.origin) return null;
  if (
    url.pathname === window.location.pathname &&
    url.search === window.location.search
  )
    return null;
  return url;
};

// UnsavedGuard asks before edits not yet saved are lost: a link to another
// page asks in a dialog, and a reload or a closed tab in the browser's own.
// message is the question, such as "Leave without saving 3 variable
// changes?". It does nothing while dirty is false.
export const UnsavedGuard = ({
  dirty,
  message
}: {
  dirty: boolean;
  message: string;
}) => {
  const router = useRouter();
  const [leaving, setLeaving] = useState<URL | null>(null);
  useEffect(() => {
    if (!dirty) return;
    const unload = (event: BeforeUnloadEvent) => event.preventDefault();
    // In the capture phase, before the link's own handler would navigate.
    const click = (event: MouseEvent) => {
      const url = leavingBy(event);
      if (!url) return;
      event.preventDefault();
      event.stopPropagation();
      setLeaving(url);
    };
    window.addEventListener("beforeunload", unload);
    window.addEventListener("click", click, true);
    return () => {
      window.removeEventListener("beforeunload", unload);
      window.removeEventListener("click", click, true);
    };
  }, [dirty]);
  return (
    <ConfirmDialog
      open={leaving != null}
      onCancel={() => setLeaving(null)}
      title={message}
      detail="What was changed here is lost."
      confirmLabel="Leave"
      cancelLabel="Keep editing"
      onConfirm={() => {
        if (leaving)
          router.push(leaving.pathname + leaving.search + leaving.hash);
      }}
    />
  );
};
