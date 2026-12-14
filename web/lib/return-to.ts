// Returning here would land on the form again.
const refused = new Set(["/sign-in"]);

// Only its shape matters: resolving to any other origin means off-site.
const base = "http://meridian.invalid";

// Refuses //host and /\host (browsers read another host) and control characters (URL parsing strips them).
const isLocalPath = (value: string): boolean => {
  return (
    value.startsWith("/") &&
    !value.startsWith("//") &&
    // biome-ignore lint/suspicious/noControlCharactersInRegex: refusing control characters is the point
    !/[\\\u0000-\u001f\u007f]/.test(value)
  );
};

// Checked again after parsing: dot segments can turn "/..//host" into "//host".
export const safeReturnTo = (value: string | null | undefined): string => {
  if (!value || !isLocalPath(value)) return "/";
  let url: URL;
  try {
    url = new URL(value, base);
  } catch {
    return "/";
  }
  const path = url.pathname + url.search;
  if (url.origin !== base || refused.has(url.pathname) || !isLocalPath(path)) {
    return "/";
  }
  return path;
};
