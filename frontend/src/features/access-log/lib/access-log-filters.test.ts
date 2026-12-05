import { describe, expect, it } from "vitest";
import {
  NO_ACCESS_LOG_FILTERS,
  accessLogParams,
  statusRange,
} from "./access-log-filters";

// Proxmox's four presets, as AccessLogView.js getFilter sends them, and a
// status code, which is its own range.
it.each([
  ["success", { max_status: 399 }],
  ["error", { min_status: 400 }],
  ["client-error", { min_status: 400, max_status: 499 }],
  ["server-error", { min_status: 500 }],
  ["404", { min_status: 404, max_status: 404 }],
  ["", {}],
  ["99", {}],
])("the status %j is %j", (status, range) => {
  expect(statusRange(status)).toEqual(range);
});

describe("accessLogParams", () => {
  const filters = {
    ...NO_ACCESS_LOG_FILTERS,
    authId: "alice@pve ",
    authIdExact: true,
    client: " 192.0.2.5 ",
    status: "error",
    since: "2026-01-01T10:00",
    until: "2026-01-01T11:00",
  };

  // Since and Until apply only off live mode, and Until counts to the end of its minute.
  it("sends the filters, and the time range only when not live", () => {
    const live = accessLogParams(filters, true);
    expect(live.toString()).toBe(
      "auth_id=alice%40pve+&client=192.0.2.5&auth_id_exact=true&min_status=400",
    );
    const span = accessLogParams(filters, false);
    const since = Number(span.get("since"));
    expect(Number(span.get("until"))).toBe(since + 3600 + 59);
  });
});
