// A log line's level, the way Meridian stores it (server/src/telemetry/
// levels.rs): a JSON line's level, severity or lvl field; else a leading
// DEBUG, INFO, WARN, ERROR, FATAL or PANIC word; else info for stdout and
// error for stderr. Live lines carry no level, so the viewer works it out
// the same way and a live line counts where its stored copy would.
import { type JSONObject, jsonObjectOf } from "@/lib/logs/structured";

export type Level = "debug" | "info" | "warn" | "error";

const LEADING = /^[[\s]*(debug|info|warn|warning|error|fatal|panic)\b/i;

const normalize = (raw: unknown): Level | null => {
  if (typeof raw !== "string") return null;
  switch (raw.trim().toLowerCase()) {
    case "debug":
    case "trace":
      return "debug";
    case "info":
      return "info";
    case "warn":
    case "warning":
      return "warn";
    case "error":
    case "err":
    case "fatal":
    case "panic":
    case "critical":
      return "error";
  }
  return null;
};

// levelOf is a line's level. stream is "out" or "err"; object is the line
// parsed, when it is one JSON object (jsonObjectOf), so a caller that has
// parsed it already doesn't parse it again.
export const levelOf = (
  message: string,
  stream: string | undefined,
  object: JSONObject | null = jsonObjectOf(message)
): Level => {
  if (object) {
    for (const key of ["level", "severity", "lvl"]) {
      const level = normalize(object[key]);
      if (level) return level;
    }
  }
  const word = LEADING.exec(message.trim());
  if (word) return normalize(word[1]) ?? "info";
  return stream === "err" ? "error" : "info";
};

// isLevel narrows a stored row's level.
export const isLevel = (value: unknown): value is Level => {
  return (
    value === "debug" ||
    value === "info" ||
    value === "warn" ||
    value === "error"
  );
};
