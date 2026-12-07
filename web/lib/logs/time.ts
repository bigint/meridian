import { fnv1a } from "@/lib/text";

// Docker's RFC3339Nano.
const TIMESTAMP =
  /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d+))?(Z|[+-]\d\d:\d\d)$/;

// The same key for "…:27.28Z" and "…:27.280000000Z".
export const stamp = (text: string): { key: number; exact: string } | null => {
  const match = TIMESTAMP.exec(text);
  if (!match) return null;
  const whole = Date.parse(`${match[1]}${match[3]}`);
  if (Number.isNaN(whole)) return null;
  const fraction = (match[2] ?? "").slice(0, 9).padEnd(9, "0");
  return {
    key: whole + Number(`0.${fraction}`) * 1000,
    exact: `${whole / 1000}.${fraction}`
  };
};

// A live line and its stored copy get the same one.
export const lineIdentity = (exact: string, message: string): string => {
  return `${exact}|${message.length}|${fnv1a(message)}`;
};
