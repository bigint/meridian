"use client";

import { useSyncExternalStore } from "react";
import { cx } from "@/lib/cx";
import { themeFrom } from "@/lib/theme";
import { Icon, type IconName } from "./icon";
import { Segmented, segmentClass } from "./ui/segmented";

export type Theme = "light" | "dark" | null;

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

// The choice lives on <html data-theme>, so every switch on the page reads it
// from there and they never disagree. The prop is only what the server
// rendered, until the page is hydrated.
const subscribe = (changed: () => void) => {
  const watch = new MutationObserver(changed);
  watch.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["data-theme"]
  });
  return () => watch.disconnect();
};

const chosen = (): Theme => {
  return themeFrom(document.documentElement.dataset.theme);
};

// System, light or dark. The page's color-scheme decides every colour (see
// app.css); a cookie remembers the choice so the server renders it with no
// flash. System clears both and follows the operating system again.
export const ThemeSwitch = ({ theme: rendered }: { theme: Theme }) => {
  const theme = useSyncExternalStore(subscribe, chosen, () => rendered);

  const pick = (value: Theme) => {
    saveTheme(value);
  };

  return (
    <Segmented className="w-full" role="group" aria-label="Theme">
      {OPTIONS.map((option) => (
        <button
          key={option.name}
          type="button"
          onClick={() => pick(option.value)}
          aria-pressed={theme === option.value}
          className={cx(
            segmentClass(),
            "inline-flex h-7 flex-1 items-center justify-center gap-1.5 icons:size-3.5"
          )}
        >
          <Icon name={option.icon} />
          {option.name}
        </button>
      ))}
    </Segmented>
  );
};
