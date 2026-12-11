const names = new Intl.DisplayNames(["en"], { type: "region" });

export const countryName = (code: string): string => {
  if (!/^[A-Za-z]{2}$/.test(code)) return code === "" ? "Unknown" : code;
  return names.of(code.toUpperCase()) ?? code;
};
