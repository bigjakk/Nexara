/** Ceph's duration units, as pve-manager's health-mute `ttl` pattern lists them. */
const UNITS =
  "s|sec|seconds?|m|min|minutes?|h|hr|hours?|d|days?|w|wk|weeks?|mo|months?|y|yr|years?";

const TTL = new RegExp(
  `^\\d+[ \\t]*(?:${UNITS})(?:[ \\t]*\\d+[ \\t]*(?:${UNITS}))*$`,
);

/** Whether `ttl` is a duration Ceph takes: amount and unit pairs ("1d12h"). */
export function isCephTTL(ttl: string): boolean {
  return TTL.test(ttl);
}

/** The quick picks of Proxmox's Duration box (HealthMute.js), as Ceph spells them. */
export const MUTE_PRESETS = [
  { key: "presetHour", ttl: "1h" },
  { key: "presetDay", ttl: "1d" },
  { key: "presetWeek", ttl: "1w" },
  { key: "presetFourWeeks", ttl: "4w" },
] as const;
