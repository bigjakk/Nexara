/**
 * PBS's Record Size check (www/Utils.js validateZfsRecordSize, the server's
 * verify_zfs_recordsize): digits with an optional k or m, a power of two from
 * 512 bytes to 16m. Empty is no record size, which PBS allows. Returns the
 * reason it is refused, or null.
 */
export function recordSizeProblem(value: string): "format" | "range" | null {
  if (value === "") return null;
  const match = /^([1-9][0-9]*)([km])?$/i.exec(value);
  if (!match) return "format";
  let bytes = Number(match[1]);
  const suffix = match[2]?.toLowerCase();
  if (suffix === "k") bytes *= 1024;
  else if (suffix === "m") bytes *= 1024 * 1024;
  const powerOfTwo = Number.isInteger(Math.log2(bytes));
  return bytes < 512 || bytes > 16 * 1024 * 1024 || !powerOfTwo
    ? "range"
    : null;
}

/** widget-toolkit's render_zfs_health: ONLINE is fine, DEGRADED a warning, the rest a fault. */
export function zfsHealthTone(health: string): "ok" | "warn" | "bad" {
  if (health === "ONLINE") return "ok";
  if (health === "DEGRADED") return "warn";
  return "bad";
}
