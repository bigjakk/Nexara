import { expect, it } from "vitest";
import {
  parseRoute,
  printRoute,
  routeProblems,
  type StaticRoute,
} from "./sdn-routes";

const route = (r: Partial<StaticRoute>): StaticRoute => ({
  prefix: "192.0.2.128/25",
  via: "192.0.2.1",
  iface: "",
  distance: "",
  ...r,
});

it.each([
  ["prefix=192.0.2.128/25,via=192.0.2.1", route({})],
  [
    "prefix=0.0.0.0/0,iface=eth0,distance=20",
    route({ prefix: "0.0.0.0/0", via: "", iface: "eth0", distance: "20" }),
  ],
])("parses %s and prints it back", (raw, want) => {
  expect(parseRoute(raw)).toEqual(want);
  expect(printRoute(want)).toBe(raw);
});

it("keeps a key it has no field for, in place", () => {
  const base = "prefix=192.0.2.0/24,metric=5,via=192.0.2.1";
  expect(
    printRoute(route({ prefix: "192.0.2.0/24", distance: "9" }), base),
  ).toBe("prefix=192.0.2.0/24,metric=5,via=192.0.2.1,distance=9");
});

it.each<[string, Partial<StaticRoute>, string[]]>([
  ["a valid route", {}, []],
  ["an IPv6 default route", { prefix: "::/0", via: "2001:db8::1" }, []],
  ["a prefix without a length", { prefix: "192.0.2.0" }, ["prefix"]],
  ["a length past 32", { prefix: "192.0.2.0/33" }, ["prefix"]],
  ["a bad gateway", { via: "192.0.2.300" }, ["via"]],
  ["a distance of 0", { distance: "0" }, ["distance"]],
  ["a distance of 256", { distance: "256" }, ["distance"]],
  ["an interface with a comma", { iface: "a,b" }, ["iface"]],
  ["neither gateway nor interface", { via: "" }, ["needHop"]],
  ["a link-local gateway alone", { via: "fe80::1" }, ["needIface"]],
  [
    "a link-local gateway with an interface",
    { via: "fe80::1", iface: "eth0" },
    [],
  ],
])("%s", (_name, over, want) => {
  expect(routeProblems(route(over))).toEqual(want);
});
