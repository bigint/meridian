"use client";

import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useState
} from "react";

export type Crumb = { label: string; href?: string };

// A layout effect, so the trail is set before the first paint; on the server,
// where layout effects only warn, a plain one.
const useIsoLayoutEffect =
  typeof window === "undefined" ? useEffect : useLayoutEffect;

const Current = createContext<Crumb[] | null>(null);
const Setter = createContext<(crumbs: Crumb[] | null) => void>(() => undefined);

// Holds the breadcrumbs the page on screen set, for the top bar to show.
// Without any, the top bar names the place the path belongs to.
export const CrumbsProvider = ({ children }: { children: React.ReactNode }) => {
  const [crumbs, setCrumbs] = useState<Crumb[] | null>(null);
  return (
    <Setter.Provider value={setCrumbs}>
      <Current.Provider value={crumbs}>{children}</Current.Provider>
    </Setter.Provider>
  );
};

// A page sets its breadcrumbs, first to last; every one but the last may link.
// They go when the page does. The array may be built inline: only what it
// says matters, not which array it is.
export const useCrumbs = (crumbs: Crumb[]): void => {
  const set = useContext(Setter);
  const key = JSON.stringify(crumbs);
  const stable = useMemo(() => JSON.parse(key) as Crumb[], [key]);
  useIsoLayoutEffect(() => {
    set(stable);
    return () => set(null);
  }, [set, stable]);
};

// The breadcrumbs a page set, or null.
export const useCurrentCrumbs = (): Crumb[] | null => {
  return useContext(Current);
};
