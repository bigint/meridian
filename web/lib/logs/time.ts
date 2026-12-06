// Docker's RFC3339Nano: the whole seconds, the digits below a second, and
// the zone. One copy for every reader of log and request times.
export const TIMESTAMP =
  /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d+))?(Z|[+-]\d\d:\d\d)$/;

// parseTime is a timestamp as a sortable number: milliseconds, plus the
// digits below a millisecond as a fraction of one. null when it isn't one.
export const parseTime = (text: string): number | null => {
  const match = TIMESTAMP.exec(text);
  if (!match) return null;

  const fraction = (match[2] ?? "").padEnd(3, "0");
  const milliseconds = Date.parse(
    `${match[1]}.${fraction.slice(0, 3)}${match[3]}`
  );
  return Number.isNaN(milliseconds)
    ? null
    : milliseconds + Number(`0.${fraction.slice(3) || "0"}`);
};
