import { useState } from "react";
import { cx } from "@/lib/cx";
import { Icon, type IconName } from "./icon";
import { Segmented, segmentClass } from "./ui/segmented";

type Theme = "light" | "dark" | null;

const OPTIONS: { name: string; value: Theme; icon: IconName }[] = [
  { name: "System", value: null, icon: "system" },
  { name: "Light", value: "light", icon: "light" },
  { name: "Dark", value: "dark", icon: "dark" }
];

// saveTheme applies the choice to the page and remembers it in a cookie.
const saveTheme = (value: Theme) => {
  const root = document.documentElement;
  if (value === null) {
    delete root.dataset.theme;
    // biome-ignore lint/suspicious/noDocumentCookie: the Cookie Store API isn't in every browser Meridian supports
    document.cookie = "theme=; path=/; max-age=0; SameSite=Lax";
  } else {
    root.dataset.theme = value;
    // biome-ignore lint/suspicious/noDocumentCookie: the Cookie Store API isn't in every browser Meridian supports
    document.cookie = `theme=${value}; path=/; max-age=31536000; SameSite=Lax`;
  }
};

// chosen is the theme on <html data-theme>, which public/theme.js sets from
// the cookie before the page paints, or null for the system's.
const chosen = (): Theme => {
  const value = document.documentElement.dataset.theme;
  return value === "light" || value === "dark" ? value : null;
};

// System, light or dark. The page's color-scheme decides every colour (see
// app.css); a cookie remembers the choice so the next load paints it with no
// flash. System clears both and follows the operating system again.
export const ThemeSwitch = () => {
  const [theme, setTheme] = useState(chosen);

  const pick = (value: Theme) => {
    saveTheme(value);
    setTheme(value);
  };

  return (
    <Segmented className="w-full" role="group" aria-label="Theme">
      {OPTIONS.map((option) => (
        <button
          key={option.name}
          type="button"
          onClick={() => pick(option.value)}
          aria-pressed={theme === option.value}
          className={cx(segmentClass(), "flex-1")}
        >
          <Icon name={option.icon} />
          {option.name}
        </button>
      ))}
    </Segmented>
  );
};
