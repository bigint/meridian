import {
  createContext,
  useContext,
  useLayoutEffect,
  useMemo,
  useState
} from "react";

// Another service of the same project, picked from the crumb.
export type CrumbSwitch = { id: string; project: string };

export type Crumb = {
  label: string;
  href?: string;
  switch?: CrumbSwitch;
};

const Current = createContext<Crumb[] | null>(null);
const Setter = createContext<(crumbs: Crumb[] | null) => void>(() => undefined);

export const CrumbsProvider = ({ children }: { children: React.ReactNode }) => {
  const [crumbs, setCrumbs] = useState<Crumb[] | null>(null);
  return (
    <Setter.Provider value={setCrumbs}>
      <Current.Provider value={crumbs}>{children}</Current.Provider>
    </Setter.Provider>
  );
};

// The array may be built inline: only its contents matter.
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

export const useCurrentCrumbs = (): Crumb[] | null => {
  return useContext(Current);
};
