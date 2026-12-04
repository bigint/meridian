import { pluralize } from "@/lib/text";

// Every time the app shows is UTC, in one locale (month first, no padded
// day): "Dec 3", "December 3, 2026", "14:12 UTC". A clock that stands alone
// says UTC; a column of them says it once, in its header.

// A time as the API sends it (ISO 8601), as milliseconds, or a Date.
export type Time = Date | number | string;

const toDate = (time: Time): Date => {
  return time instanceof Date ? time : new Date(time);
};

// pad is a number with leading zeros to width digits: pad(7) is "07",
// pad(42, 3) is "042".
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

const WEEKDAYS = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday"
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

// clock is a time of day: "14:12".
export const clock = (time: Time): string => {
  const d = toDate(time);
  return `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}`;
};

// clockUtc is a clock that stands alone: "14:12 UTC".
export const clockUtc = (time: Time): string => {
  return `${clock(time)} UTC`;
};

// clockSeconds is a time of day to the second: "14:12:04".
export const clockSeconds = (time: Time): string => {
  const d = toDate(time);
  return `${clock(d)}:${pad(d.getUTCSeconds())}`;
};

// clockMs is a time of day to the millisecond, as log lines show it:
// "14:12:04.412".
export const clockMs = (time: Time): string => {
  const d = toDate(time);
  return `${clockSeconds(d)}.${pad(d.getUTCMilliseconds(), 3)}`;
};

// shortDate is a day: "Dec 3".
export const shortDate = (time: Time): string => {
  const d = toDate(time);
  return `${SHORT_MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}`;
};

// longDate is a day in full: "December 3, 2026".
export const longDate = (time: Time): string => {
  const d = toDate(time);
  return `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}, ${d.getUTCFullYear()}`;
};

// longTime is a moment in full, as a tooltip gives it: "December 3, 2026,
// 08:37 UTC".
export const longTime = (time: Time): string => {
  return `${longDate(time)}, ${clockUtc(time)}`;
};

// weekday is a day's name: "Tuesday".
export const weekday = (time: Time): string => {
  return WEEKDAYS[toDate(time).getUTCDay()] ?? "";
};

// dayKey is a day as a sortable key, "2026-12-03": two times have the same
// key only on the same day of the same year.
export const dayKey = (time: Time): string => {
  return toDate(time).toISOString().slice(0, 10);
};

export const sameDay = (a: Time, b: Time): boolean => {
  return dayKey(a) === dayKey(b);
};

// duration is a span of seconds the short way: "41 s", "2 m 5 s", "1 h 4 m".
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

// timeAgoInWords says how far apart two times are, in words: "less than a
// minute", "5 minutes", "about 2 hours", "3 days", "about 1 month", "over 1
// year".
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
