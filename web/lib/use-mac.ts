"use client";

import { useSyncExternalStore } from "react";

type Platform = { userAgentData?: { platform?: string } };

// Whether the keyboard is a Mac's, for a shortcut's hint: ⌘K there, Ctrl K
// elsewhere. Some browsers only say so in navigator.platform.
const onApple = (): boolean => {
  const platform =
    (navigator as Navigator & Platform).userAgentData?.platform ||
    navigator.platform;
  return /mac|iphone|ipad|ipod/i.test(platform);
};
const never = () => () => undefined;

// useMac is whether the keyboard is a Mac's. The server can't tell, so it
// renders the Mac's.
export const useMac = (): boolean => {
  return useSyncExternalStore(never, onApple, () => true);
};
