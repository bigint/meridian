import {
  type Dispatch,
  type SetStateAction,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore
} from "react";

export const LIVE_EVERY = 10_000;

const onVisibility = (changed: () => void) => {
  document.addEventListener("visibilitychange", changed);
  return () => document.removeEventListener("visibilitychange", changed);
};
const usePageHidden = () =>
  useSyncExternalStore(
    onVisibility,
    () => document.visibilityState === "hidden",
    () => false
  );

export const useLive = ({
  relative,
  ready,
  viewKey,
  setRan
}: {
  relative: number | null | undefined;
  ready: boolean;
  viewKey: string;
  setRan: Dispatch<SetStateAction<{ key: string; at: number } | null>>;
}) => {
  const [live, setLive] = useState(true);
  const hidden = usePageHidden();
  const following = live && relative != null;
  const scroller = useRef<HTMLElement>(null);
  useEffect(() => {
    if (!following || hidden || !ready) return;
    const timer = setTimeout(() => {
      if ((scroller.current?.scrollTop ?? 0) <= 4)
        setRan({ key: viewKey, at: Date.now() });
    }, LIVE_EVERY);
    return () => clearTimeout(timer);
  }, [following, hidden, ready, viewKey, setRan]);
  return { following, setLive, scroller };
};
