import { describe, expect, it } from "vitest";
import { localToUtc, utcToLocal } from "./backup-schedule";

const at = (weekday: number, h: number, m = 0) => ({
  weekday,
  minutes: h * 60 + m,
});

describe("backup schedule time zones", () => {
  it.each([
    ["UTC", 0, at(1, 1), at(1, 1)],
    ["east of UTC crosses back a day", 120, at(1, 1), at(0, 23)],
    ["west of UTC crosses forward a day", -300, at(6, 22), at(0, 3)],
    ["Sunday before UTC wraps the week", 60, at(0, 0), at(6, 23)],
    ["half an hour east keeps the minutes", 330, at(1, 6, 30), at(1, 1)],
    ["half an hour east, the run's own minute", 330, at(1, 6, 7), at(1, 0, 37)],
  ])("%s", (_n, offset, local, utc) => {
    expect(localToUtc(local, offset)).toEqual(utc);
    expect(utcToLocal(utc, offset)).toEqual(local);
  });
});
