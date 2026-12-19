const DAY = 1440;
const WEEK = 7 * DAY;

/** A weekday (0 is Sunday) and the minutes since midnight. */
export interface Slot {
  weekday: number;
  minutes: number;
}

/** `delta` minutes on, wrapping the week. */
function shift(slot: Slot, delta: number): Slot {
  const total =
    (((slot.weekday * DAY + slot.minutes + delta) % WEEK) + WEEK) % WEEK;
  return { weekday: Math.floor(total / DAY), minutes: total % DAY };
}

/**
 * The UTC slot of a local one. `offsetMinutes` is local time minus UTC
 * (`-getTimezoneOffset()`): weekday and time move together, so a local Monday
 * 01:00 can be a UTC Sunday.
 */
export function localToUtc(local: Slot, offsetMinutes: number): Slot {
  return shift(local, -offsetMinutes);
}

/** The local slot of a UTC one. */
export function utcToLocal(utc: Slot, offsetMinutes: number): Slot {
  return shift(utc, offsetMinutes);
}

/** The browser's offset now. */
export function browserOffsetMinutes(): number {
  return -new Date().getTimezoneOffset();
}
