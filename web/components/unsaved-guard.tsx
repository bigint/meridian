import { useQueryClient } from "@tanstack/react-query";
import { useBlocker } from "@tanstack/react-router";
import { useRef } from "react";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";

// Asks before any way off the page: a link, Back, search, or an action that opens another page.
export const UnsavedGuard = ({
  dirty,
  message
}: {
  dirty: boolean;
  message: string;
}) => {
  const client = useQueryClient();
  const left = useRef(false);
  const leaving = useBlocker({
    // A change of the query alone keeps the page, and what was typed in it.
    shouldBlockFn: ({ current, next }) => current.pathname !== next.pathname,
    enableBeforeUnload: dirty,
    disabled: !dirty,
    withResolver: true
  });
  return (
    <ConfirmDialog
      open={leaving.status === "blocked"}
      onCancel={() => {
        // The dialog closes after either answer.
        if (left.current) return;
        leaving.reset?.();
        // An action that was leaving marked these stale, for the next page to read again.
        void client.refetchQueries({
          type: "active",
          predicate: (query) => query.state.isInvalidated
        });
      }}
      title={message}
      detail="What was changed here is lost."
      confirmLabel="Leave"
      cancelLabel="Keep editing"
      onConfirm={() => {
        left.current = true;
        leaving.proceed?.();
      }}
    />
  );
};
