// The agent versions in play. A version is "0.9.2" or "v0.9.2", maybe with a
// suffix; ones that don't read as numbers sort below every number.

const parts = (version: string): number[] | null => {
  const m = /^v?(\d+(?:\.\d+)*)/.exec(version.trim());
  return m?.[1] ? m[1].split(".").map(Number) : null;
};

// compareVersions orders two versions, newest last.
const compareVersions = (a: string, b: string): number => {
  const x = parts(a);
  const y = parts(b);
  if (!x || !y) return x ? 1 : y ? -1 : a.localeCompare(b);
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const d = (x[i] ?? 0) - (y[i] ?? 0);
    if (d !== 0) return d;
  }
  return 0;
};

// newest is the highest version reported, or null when none is.
export const newest = (versions: readonly (string | null)[]): string | null => {
  let best: string | null = null;
  for (const v of versions) {
    if (v && (best === null || compareVersions(v, best) > 0)) best = v;
  }
  return best;
};

// isBehind says a version is older than the newest reported.
export const isBehind = (
  version: string | null | undefined,
  latest: string | null
): boolean => {
  return Boolean(version && latest && compareVersions(version, latest) < 0);
};
