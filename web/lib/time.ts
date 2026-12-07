import { pluralize } from "@/lib/text";

// Every time shown is UTC; a lone clock says UTC, a column says it once in its header.

export type Time = Date | number | string;

const toDate = (time: Time): Date => {
  return time instanceof Date ? time : new Date(time);
};

export const pad = (n: number, width = 2): string => {
  return String(n).padStart(width, "0");
};

const MONTHS = [
  "January",
  "February",
  "March",
  "April",
  "May",
  "June",
  "July",
  "August",
  "September",
  "October",
  "November",
  "December"
] as const;

const SHORT_MONTHS = [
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
] as const;

export const SHORT_WEEKDAYS = [
  "Sun",
  "Mon",
  "Tue",
  "Wed",
  "Thu",
  "Fri",
  "Sat"
] as const;

export const clock = (time: Time): string => {
  const d = toDate(time);
  return `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}`;
};

export const clockUtc = (time: Time): string => {
  return `${clock(time)} UTC`;
};

export const clockSeconds = (time: Time): string => {
  const d = toDate(time);
  return `${clock(d)}:${pad(d.getUTCSeconds())}`;
};

export const clockMs = (time: Time): string => {
  const d = toDate(time);
  return `${clockSeconds(d)}.${pad(d.getUTCMilliseconds(), 3)}`;
};

export const shortDate = (time: Time): string => {
  const d = toDate(time);
  return `${SHORT_MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}`;
};

export const longDate = (time: Time): string => {
  const d = toDate(time);
  return `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}, ${d.getUTCFullYear()}`;
};

export const longTime = (time: Time): string => {
  return `${longDate(time)}, ${clockUtc(time)}`;
};

export const dayKey = (time: Time): string => {
  return toDate(time).toISOString().slice(0, 10);
};

export const sameDay = (a: Time, b: Time): boolean => {
  return dayKey(a) === dayKey(b);
};

export const duration = (seconds: number): string => {
  const s = Math.round(seconds);
  if (s < 60) return `${s} s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} m ${s % 60} s`;
  return `${Math.floor(m / 60)} h ${m % 60} m`;
};

const minutesInDay = 1440;
const minutesInMonth = 43200;
const minutesInYear = 525600;

export const timeAgoInWords = (from: Date, to: Date): string => {
  const seconds = Math.round(Math.abs(to.getTime() - from.getTime()) / 1000);
  const minutes = Math.round(seconds / 60);

  if (minutes < 2) return minutes === 0 ? "less than a minute" : "1 minute";
  if (minutes < 45) return `${minutes} minutes`;
  if (minutes < 90) return "about 1 hour";
  if (minutes < minutesInDay) {
    return `about ${pluralize(Math.round(minutes / 60), "hour")}`;
  }
  if (minutes < 2520) return "1 day";
  if (minutes < minutesInMonth) {
    return pluralize(Math.round(minutes / minutesInDay), "day");
  }
  if (minutes < 86400) {
    return `about ${pluralize(Math.round(minutes / minutesInMonth), "month")}`;
  }
  if (minutes < minutesInYear) {
    return pluralize(Math.round(minutes / minutesInMonth), "month");
  }

  const years = Math.floor(minutes / minutesInYear);
  const remainder = minutes % minutesInYear;
  if (remainder < minutesInYear / 4) return `about ${pluralize(years, "year")}`;
  if (remainder < (minutesInYear * 3) / 4)
    return `over ${pluralize(years, "year")}`;
  return `almost ${pluralize(years + 1, "year")}`;
};
