import {
  createContext,
  useContext,
  useLayoutEffect,
  useMemo,
  useState
} from "react";

// What a crumb can switch between: the projects, or one project's services.
export type CrumbSwitch =
  | { kind: "project"; id: string }
  | { kind: "service"; id: string; project: string };

export type Crumb = { label: string; href?: string; switch?: CrumbSwitch };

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
  // A layout effect, so the trail is set before the first paint.
  useLayoutEffect(() => {
    set(stable);
    return () => set(null);
  }, [set, stable]);
};

// The breadcrumbs a page set, or null.
export const useCurrentCrumbs = (): Crumb[] | null => {
  return useContext(Current);
};
