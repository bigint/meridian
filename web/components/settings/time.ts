const shortMonths = [
  "Jan",
  "Feb",
  "Mar",
  "Apr",
  "May",
  "Jun",
  "Jul",
  "Aug",
  "Sep",
  "Oct",
  "Nov",
  "Dec"
];

// span is how long a number of milliseconds is, in the boards' short words:
// "4 s", "5 min", "3 h", "2 d".
export const span = (ms: number): string => {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s} s`;
  const min = Math.floor(s / 60);
  if (min < 60) return `${min} min`;
  const h = Math.floor(min / 60);
  if (h < 48) return `${h} h`;
  return `${Math.floor(h / 24)} d`;
};

// day is a date as the boards write it, in UTC: "2 Dec 2026".
export const day = (time: Date): string => {
  return `${time.getUTCDate()} ${shortMonths[time.getUTCMonth()]} ${time.getUTCFullYear()}`;
};

// dateOf reads an API time, or null when there is none or it isn't one.
export const dateOf = (text: string | null | undefined): Date | null => {
  if (!text) return null;
  const date = new Date(text);
  return Number.isNaN(date.getTime()) ? null : date;
};
