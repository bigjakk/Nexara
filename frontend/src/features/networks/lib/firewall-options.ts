import { isDefaultKeySegment, splitSegments } from "@/lib/property-string";

/**
 * The cluster firewall's log rate limit, pve-firewall's pve-fw-log-ratelimit
 * format (src/PVE/Firewall.pm): `[enable=]<1|0>,rate=<N>/<unit>,burst=<N>`,
 * enable its default key. The bounds are the API's (decision 9): any
 * `[1-9][0-9]*` per unit and a burst of 0 to 10000, tighter than Proxmox's
 * editor (1 to 99, FirewallLograteEdit.js); Proxmox itself refuses a limit
 * iptables cannot apply (verify_log_ratelimit), and that refusal is shown.
 */

export const LOG_RATE_UNITS = ["second", "minute", "hour", "day"] as const;
export type LogRateUnit = (typeof LOG_RATE_UNITS)[number];

export interface LogRatelimit {
  enable: boolean;
  /** Messages per unit. */
  rate: number;
  unit: LogRateUnit;
  /** Messages logged before the rate applies; null sends none (Proxmox's 5). */
  burst: number | null;
}

/** What Proxmox applies while the option is unset. */
export const DEFAULT_LOG_RATELIMIT: LogRatelimit = {
  enable: true,
  rate: 1,
  unit: "second",
  burst: 5,
};

export const MAX_LOG_BURST = 10000;

/** pve-common's parse_boolean. */
function parseBoolean(v: string): boolean | undefined {
  if (/^(1|on|yes|true)$/i.test(v)) return true;
  if (/^(0|off|no|false)$/i.test(v)) return false;
  return undefined;
}

/** A stored value as Proxmox reads it, its defaults for what it leaves out. */
export function parseLogRatelimit(value: string | undefined): LogRatelimit {
  const out = { ...DEFAULT_LOG_RATELIMIT };
  for (const seg of splitSegments(value ?? "")) {
    if (isDefaultKeySegment(seg, "enable")) {
      out.enable = parseBoolean(seg.value) ?? out.enable;
    } else if (seg.key === "rate") {
      const m = /^([1-9][0-9]*)\/(second|minute|hour|day)$/.exec(seg.value);
      if (m?.[1] !== undefined && m[2] !== undefined) {
        out.rate = Number(m[1]);
        out.unit = m[2] as LogRateUnit;
      }
    } else if (seg.key === "burst" && /^[0-9]+$/.test(seg.value)) {
      out.burst = Number(seg.value);
    }
  }
  return out;
}

/** The value to send, every key spelled out as Proxmox's editor sends it. */
export function printLogRatelimit(v: LogRatelimit): string {
  const parts = [
    `enable=${v.enable ? "1" : "0"}`,
    `rate=${String(v.rate)}/${v.unit}`,
  ];
  if (v.burst !== null) parts.push(`burst=${String(v.burst)}`);
  return parts.join(",");
}

/** The field outside the API's bounds, or null. */
export function logRatelimitProblem(v: LogRatelimit): "rate" | "burst" | null {
  if (!Number.isInteger(v.rate) || v.rate < 1) return "rate";
  if (
    v.burst !== null &&
    (!Number.isInteger(v.burst) || v.burst < 0 || v.burst > MAX_LOG_BURST)
  ) {
    return "burst";
  }
  return null;
}
