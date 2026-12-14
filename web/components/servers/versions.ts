// Versions that don't read as numbers sort below every number.

const parts = (version: string): number[] | null => {
  const m = /^v?(\d+(?:\.\d+)*)/.exec(version.trim());
  return m?.[1] ? m[1].split(".").map(Number) : null;
};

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

// A development build has no release, so no agent is behind it.
export const releaseOf = (version: string): string | null =>
  /^v?\d/.test(version) ? version : null;

export const isBehind = (
  version: string | null | undefined,
  release: string | null
): boolean => {
  return Boolean(version && release && compareVersions(version, release) < 0);
};
