"use client";

import { usePathname } from "next/navigation";
import { useEffect, useSyncExternalStore } from "react";
import { AlertBox } from "@/components/page";
import { currentFlash, flashArrived, subscribeFlash } from "@/lib/flash";

// FlashMessages shows the notice a change left for this page, as text. It
// goes once the person is on another page, and doesn't come back when they
// return.
export const FlashMessages = () => {
  const pathname = usePathname();
  const flash = useSyncExternalStore(subscribeFlash, currentFlash, () => null);

  useEffect(() => flashArrived(pathname), [pathname]);

  if (!flash || flash.path !== pathname) return null;
  return (
    <div key={flash.id} className="contents">
      {flash.notice && <AlertBox>{flash.notice}</AlertBox>}
      {flash.alert && <AlertBox tone="bad">{flash.alert}</AlertBox>}
    </div>
  );
};
