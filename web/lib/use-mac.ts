import { useSyncExternalStore } from "react";

type Platform = { userAgentData?: { platform?: string } };

// Some browsers only say so in navigator.platform.
const onApple = (): boolean => {
  const platform =
    (navigator as Navigator & Platform).userAgentData?.platform ||
    navigator.platform;
  return /mac|iphone|ipad|ipod/i.test(platform);
};
const never = () => () => undefined;

// The server can't tell, so it renders the Mac's.
export const useMac = (): boolean => {
  return useSyncExternalStore(never, onApple, () => true);
};
