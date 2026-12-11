import {
  type Dispatch,
  type SetStateAction,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore
} from "react";
import type { Ran } from "./use-run";

export const LIVE_EVERY = 10_000;

const onVisibility = (changed: () => void) => {
  document.addEventListener("visibilitychange", changed);
  return () => document.removeEventListener("visibilitychange", changed);
};
const usePageHidden = () =>
  useSyncExternalStore(
    onVisibility,
    () => document.visibilityState === "hidden"
  );

export const useLive = ({
  relative,
  ready,
  viewKey,
  setRan
}: {
  relative: number | null;
  ready: boolean;
  viewKey: string;
  setRan: Dispatch<SetStateAction<Ran>>;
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
