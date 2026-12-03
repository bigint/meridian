"use client";

import { useSyncExternalStore } from "react";
import { ThemeSwitch } from "@/components/theme-switch";
import { themeFrom } from "@/lib/theme";
import { CardBody, SettingsCard } from "./layout";

// The theme this browser is set to ("light", "dark" or "system") and what
// the system asks for, read from the page: ThemeSwitch keeps the choice on
// <html data-theme> and a cookie.
function subscribe(changed: () => void) {
  const watch = new MutationObserver(changed);
  watch.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["data-theme"]
  });
  const scheme = window.matchMedia("(prefers-color-scheme: dark)");
  scheme.addEventListener("change", changed);
  return () => {
    watch.disconnect();
    scheme.removeEventListener("change", changed);
  };
}

function snapshot(): string {
  const chosen = themeFrom(document.documentElement.dataset.theme) ?? "system";
  const dark = window.matchMedia("(prefers-color-scheme: dark)").matches;
  return `${chosen}:${dark ? "dark" : "light"}`;
}

const notes: Record<string, string> = {
  light: "Always light",
  dark: "Always dark"
};

// AppearanceCard picks this browser's theme, as the account menu does.
export function AppearanceCard() {
  const [chosen, system] = useSyncExternalStore(
    subscribe,
    snapshot,
    () => "system:light"
  ).split(":");
  const theme = chosen === "light" || chosen === "dark" ? chosen : null;
  return (
    <SettingsCard id="appearance" title="Appearance" end="this browser only">
      <CardBody className="flex-row flex-wrap items-center">
        <span id="theme-setting" className="font-medium">
          Theme
        </span>
        {/* biome-ignore lint/a11y/useSemanticElements: a group of toggle buttons, not a form, so not a fieldset */}
        <div role="group" aria-labelledby="theme-setting" className="w-64">
          <ThemeSwitch theme={theme} />
        </div>
        <span className="text-xs text-ink-muted">
          {notes[chosen ?? ""] ?? `Follows your system: ${system} right now`}
        </span>
      </CardBody>
    </SettingsCard>
  );
}
