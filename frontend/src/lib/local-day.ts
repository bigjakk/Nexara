/**
 * The local midnight that starts a YYYY-MM-DD day, `days` later, in unix
 * seconds; undefined for an empty field. A day is not always 24 hours (DST),
 * so the end of a range of days is the next day's start, never start + 86400.
 */
export function localDayStart(day: string, days = 0): number | undefined {
  if (day === "") return undefined;
  const [y = 0, m = 1, d = 1] = day.split("-").map(Number);
  return Math.floor(new Date(y, m - 1, d + days).getTime() / 1000);
}
