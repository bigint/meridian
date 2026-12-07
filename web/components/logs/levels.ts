// Must match server/src/telemetry/levels.rs, so a live line counts like its stored copy.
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

export const isLevel = (value: unknown): value is Level => {
  return (
    value === "debug" ||
    value === "info" ||
    value === "warn" ||
    value === "error"
  );
};
