import { createContext, useContext, useState } from "react";

interface Sync {
  t: number | null;
  set: (t: number | null) => void;
}

const HoverSync = createContext<Sync>({ t: null, set: () => {} });

// One hovered time for every chart in it, so their cursors move together.
export const HoverSyncProvider = ({
  children
}: {
  children: React.ReactNode;
}) => {
  const [t, set] = useState<number | null>(null);
  return <HoverSync value={{ t, set }}>{children}</HoverSync>;
};

export const useHoverSync = () => useContext(HoverSync);

// The plot's own time nearest the shared one: charts can step differently.
// None when the shared time is off this plot's span.
export const nearest = (times: readonly number[], t: number | null) => {
  const first = times[0];
  const last = times.at(-1);
  if (t == null || first == null || last == null) return null;
  const gap = (times[1] ?? first) - first;
  if (t < first - gap || t > last + gap) return null;
  let best = times[0] ?? null;
  for (const time of times) {
    if (best == null || Math.abs(time - t) < Math.abs(best - t)) best = time;
  }
  return best;
};
