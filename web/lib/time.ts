const minutesInDay = 1440;
const minutesInMonth = 43200;
const minutesInYear = 525600;

const plural = (count: number, unit: string): string => {
  return `${count} ${unit}${count === 1 ? "" : "s"}`;
};

// timeAgoInWords says how far apart two times are, in words: "less than a minute",
// "5 minutes", "about 2 hours", "3 days", "about 1 month", "over 1 year".
export const timeAgoInWords = (from: Date, to: Date): string => {
  const seconds = Math.round(Math.abs(to.getTime() - from.getTime()) / 1000);
  const minutes = Math.round(seconds / 60);

  if (minutes < 2) return minutes === 0 ? "less than a minute" : "1 minute";
  if (minutes < 45) return `${minutes} minutes`;
  if (minutes < 90) return "about 1 hour";
  if (minutes < minutesInDay) {
    return `about ${plural(Math.round(minutes / 60), "hour")}`;
  }
  if (minutes < 2520) return "1 day";
  if (minutes < minutesInMonth) {
    return plural(Math.round(minutes / minutesInDay), "day");
  }
  if (minutes < 86400) {
    return `about ${plural(Math.round(minutes / minutesInMonth), "month")}`;
  }
  if (minutes < minutesInYear) {
    return plural(Math.round(minutes / minutesInMonth), "month");
  }

  const years = Math.floor(minutes / minutesInYear);
  const remainder = minutes % minutesInYear;
  if (remainder < minutesInYear / 4) return `about ${plural(years, "year")}`;
  if (remainder < (minutesInYear * 3) / 4)
    return `over ${plural(years, "year")}`;
  return `almost ${plural(years + 1, "year")}`;
};

const months = [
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
];

const two = (n: number) => String(n).padStart(2, "0");

// longTime is a time in full, in UTC: "December 01, 2026 08:37".
export const longTime = (time: Date): string => {
  return (
    `${months[time.getUTCMonth()]} ${two(time.getUTCDate())}, ` +
    `${time.getUTCFullYear()} ${two(time.getUTCHours())}:${two(time.getUTCMinutes())}`
  );
};

// longDate is a day in full, in UTC: "December 1, 2026".
export const longDate = (time: Date): string => {
  return `${months[time.getUTCMonth()]} ${time.getUTCDate()}, ${time.getUTCFullYear()}`;
};
