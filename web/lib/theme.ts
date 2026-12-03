// themeFrom returns the theme a cookie value asks for: "light", "dark", or
// null for the system's.
export const themeFrom = (
  value: string | undefined
): "light" | "dark" | null => {
  return value === "light" || value === "dark" ? value : null;
};
