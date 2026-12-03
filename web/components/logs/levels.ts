// A log line's level, the way Meridian stores it (server/internal/telemetry/
// levels.go): a JSON line's level, severity or lvl field; else a leading
// DEBUG, INFO, WARN, ERROR, FATAL or PANIC word; else info for stdout and
// error for stderr. Live lines carry no level, so the viewer works it out
// the same way and a live line counts where its stored copy would.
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

// levelOf is a line's level. stream is "out" or "err".
export const levelOf = (message: string, stream: string | undefined): Level => {
  const trimmed = message.trim();
  if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
    try {
      const object: unknown = JSON.parse(trimmed);
      if (object && typeof object === "object" && !Array.isArray(object)) {
        const fields = object as Record<string, unknown>;
        for (const key of ["level", "severity", "lvl"]) {
          const level = normalize(fields[key]);
          if (level) return level;
        }
      }
    } catch {
      // Not JSON after all: the words decide.
    }
  }
  const word = LEADING.exec(trimmed);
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
