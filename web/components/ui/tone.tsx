// The colours of a label: one tone per meaning. Badges, chips, version cells
// and avatars all pick from these maps, so a drift state looks the same
// wherever it shows.
export type Tone = "ok" | "warn" | "bad" | "info" | "mute" | "accent";

// Filled labels: badges and avatars.
export const soft: Record<Tone, string> = {
  ok: "bg-ok-soft text-ok",
  warn: "bg-warn-soft text-warn",
  bad: "bg-bad-soft text-bad",
  info: "bg-info-soft text-info",
  mute: "bg-mute-soft text-mute",
  accent: "bg-accent-soft text-accent-strong"
};

// A bare symbol: the icon in a chip.
export const ink: Record<Tone, string> = {
  ok: "text-ok",
  warn: "text-warn",
  bad: "text-bad",
  info: "text-info",
  mute: "text-mute",
  accent: "text-accent-strong"
};

// The tone each drift state wears. "deploying" is the map's.
export const stateTone: Record<string, Tone> = {
  in_sync: "ok",
  drifted: "warn",
  missing: "bad",
  stray: "info",
  stale: "mute",
  unknown: "mute",
  deploying: "info"
};

// An avatar's tint when it stands for a person: five, picked by name.
export const avatarTone: Record<number, string> = {
  0: soft.accent,
  1: soft.info,
  2: soft.warn,
  3: soft.ok,
  4: soft.mute
};
