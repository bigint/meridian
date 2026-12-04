"use client";

import { motion } from "motion/react";
import { usePathname } from "next/navigation";
import { useEffect, useSyncExternalStore } from "react";
import { Alert } from "@/components/ui/alert";
import { announce } from "@/lib/announce";
import { currentFlash, flashArrived, subscribeFlash } from "@/lib/flash";
import { usePose } from "@/lib/motion";

// FlashMessages shows the notice a change left for this page, as text, rising
// into place. It goes once the person is on another page, and doesn't come
// back when they return. Screen readers hear it through the page's live
// region, which is there before it arrives, so the box itself stays quiet.
export const FlashMessages = () => {
  const pathname = usePathname();
  const pose = usePose("rise");
  const flash = useSyncExternalStore(subscribeFlash, currentFlash, () => null);
  const shown = flash && flash.path === pathname ? flash : null;

  useEffect(() => flashArrived(pathname), [pathname]);

  // Said once per flash, when it is on its page.
  const id = shown?.id;
  const notice = shown?.notice;
  const alert = shown?.alert;
  useEffect(() => {
    if (!id) return;
    if (alert) announce(alert, { urgent: true });
    else if (notice) announce(notice);
  }, [id, notice, alert]);

  if (!shown) return null;
  return (
    <div key={shown.id} className="contents">
      {shown.notice && (
        <motion.div {...pose}>
          <Alert live={false}>{shown.notice}</Alert>
        </motion.div>
      )}
      {shown.alert && (
        <motion.div {...pose}>
          <Alert tone="bad" live={false}>
            {shown.alert}
          </Alert>
        </motion.div>
      )}
    </div>
  );
};
