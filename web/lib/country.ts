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
