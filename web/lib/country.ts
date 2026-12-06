// A country's name in English from its ISO 3166-1 alpha-2 code ("SG" is
// Singapore). Anything that isn't one comes back as it is: Cloudflare's "XX"
// and "T1" (Tor), or "" as "Unknown".

const names = (() => {
  try {
    return new Intl.DisplayNames(["en"], { type: "region" });
  } catch {
    return null;
  }
})();

export const countryName = (code: string): string => {
  if (!/^[A-Za-z]{2}$/.test(code)) return code === "" ? "Unknown" : code;
  try {
    return names?.of(code.toUpperCase()) ?? code;
  } catch {
    return code;
  }
};
