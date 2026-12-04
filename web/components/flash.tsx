"use client";

import { motion } from "motion/react";
import { usePathname } from "next/navigation";
import { useEffect, useSyncExternalStore } from "react";
import { AlertBox } from "@/components/page";
import { currentFlash, flashArrived, subscribeFlash } from "@/lib/flash";
import { usePose } from "@/lib/motion";

// FlashMessages shows the notice a change left for this page, as text, rising
// into place. It goes once the person is on another page, and doesn't come
// back when they return.
export const FlashMessages = () => {
  const pathname = usePathname();
  const pose = usePose("rise");
  const flash = useSyncExternalStore(subscribeFlash, currentFlash, () => null);

  useEffect(() => flashArrived(pathname), [pathname]);

  if (!flash || flash.path !== pathname) return null;
  return (
    <div key={flash.id} className="contents">
      {flash.notice && (
        <motion.div {...pose}>
          <AlertBox>{flash.notice}</AlertBox>
        </motion.div>
      )}
      {flash.alert && (
        <motion.div {...pose}>
          <AlertBox tone="bad">{flash.alert}</AlertBox>
        </motion.div>
      )}
    </div>
  );
};
