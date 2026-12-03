// Pages a sign-in must never return to: it would land on the form again.
const refused = new Set(["/sign-in"]);

// The origin a candidate is resolved against. Only its shape matters: a value
// that resolves to any other origin points off-site.
const base = "http://meridian.invalid";

// isLocalPath reports whether a browser reads value as a path on this site.
// It refuses scheme-relative ("//host") and backslash ("/\host") forms, which
// browsers read as another host, and control characters, which URL parsing
// strips silently.
const isLocalPath = (value: string): boolean => {
  return (
    value.startsWith("/") &&
    !value.startsWith("//") &&
    // biome-ignore lint/suspicious/noControlCharactersInRegex: refusing control characters is the point
    !/[\\\u0000-\u001f\u007f]/.test(value)
  );
};

// safeReturnTo returns value when it is a path on this site, else "/". The
// result is checked again after parsing, because resolving dot segments can
// turn "/..//host" into "//host".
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
