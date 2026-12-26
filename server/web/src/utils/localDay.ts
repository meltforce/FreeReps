/* Calendar days as "YYYY-MM-DD" in the time zone of the browser. */

/** The IANA zone name, or UTC where the browser cannot name its zone. */
export function localTimeZone(): string {
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return !tz || tz === "Etc/Unknown" ? "UTC" : tz;
}

/** The day a moment falls on in the given zone. */
export function localDay(at: Date, timeZone: string): string {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone,
    calendar: "gregory",
    numberingSystem: "latn",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(at);
  const part = (type: string) => parts.find((p) => p.type === type)?.value;
  return `${part("year")}-${part("month")}-${part("day")}`;
}

/** Shifts a calendar day. UTC has no clock changes, so no day is 23 h long. */
export function shiftDay(day: string, days: number): string {
  return new Date(Date.parse(day) + days * 86400000).toISOString().slice(0, 10);
}

/** Formats a calendar day without moving it into another zone. */
export function formatDay(
  day: string,
  options: Intl.DateTimeFormatOptions,
): string {
  return new Date(day).toLocaleDateString("en-GB", {
    ...options,
    timeZone: "UTC",
  });
}
