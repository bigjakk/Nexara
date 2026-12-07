import { joinSegments, setSegment, splitSegments } from "@/lib/property-string";

/** A simple zone's static route, as the dialog edits it (pve-network
 *  Zones/Plugin.pm pve-sdn-static-route). */
export interface StaticRoute {
  prefix: string;
  via: string;
  iface: string;
  distance: string;
}

export type RouteProblem =
  "prefix" | "via" | "iface" | "distance" | "needHop" | "needIface";

const KEYS = ["prefix", "via", "iface", "distance"] as const;

export function parseRoute(raw: string): StaticRoute {
  const route: StaticRoute = { prefix: "", via: "", iface: "", distance: "" };
  for (const seg of splitSegments(raw)) {
    const key = seg.key;
    if (key !== null && (KEYS as readonly string[]).includes(key)) {
      route[key as (typeof KEYS)[number]] = seg.value;
    }
  }
  return route;
}

/** The property string of a route. `base` is the route as read, so a key this
 *  form has no field for keeps its bytes and its place. */
export function printRoute(route: StaticRoute, base = ""): string {
  let segs = splitSegments(base);
  for (const key of KEYS) {
    const value = route[key].trim();
    segs = setSegment(
      segs,
      (s) => s.key === key,
      value === "" ? null : `${key}=${value}`,
    );
  }
  return joinSegments(segs.filter((s) => s.raw !== ""));
}

const V4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/;

function isIPv6(s: string): boolean {
  if (!/^[0-9a-f:]+$/i.test(s) || !s.includes(":")) return false;
  const halves = s.split("::");
  if (halves.length > 2) return false;
  const groups = halves.flatMap((h) => (h === "" ? [] : h.split(":")));
  if (!groups.every((g) => /^[0-9a-f]{1,4}$/i.test(g))) return false;
  return halves.length === 2 ? groups.length < 8 : groups.length === 8;
}

const isIP = (s: string): boolean => V4.test(s) || isIPv6(s);

function isCIDR(s: string): boolean {
  const [ip = "", len = "", ...rest] = s.split("/");
  if (rest.length > 0 || !/^\d{1,3}$/.test(len)) return false;
  if (V4.test(ip)) return Number(len) <= 32;
  return isIPv6(ip) && Number(len) <= 128;
}

/** What Proxmox's static route editor refuses (www/manager6/sdn/StaticRoutes.js). */
export function routeProblems(r: StaticRoute): RouteProblem[] {
  const out: RouteProblem[] = [];
  const prefix = r.prefix.trim();
  const via = r.via.trim();
  const iface = r.iface.trim();
  const distance = r.distance.trim();
  if (!isCIDR(prefix)) out.push("prefix");
  if (via !== "" && !isIP(via)) out.push("via");
  if (iface.length > 15 || /[\s,=/]/.test(iface)) out.push("iface");
  if (distance !== "") {
    const n = Number(distance);
    if (!Number.isInteger(n) || n < 1 || n > 255) out.push("distance");
  }
  if (via === "" && iface === "") out.push("needHop");
  else if (iface === "" && /^fe[89ab][0-9a-f]:/i.test(via)) {
    out.push("needIface");
  }
  return out;
}
