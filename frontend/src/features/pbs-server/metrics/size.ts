/** The units PBS's byte size takes (HumanByte), the order of PBS's own drop-down. */
export const SIZE_UNITS = [
  "B",
  "KiB",
  "MiB",
  "GiB",
  "TiB",
  "KB",
  "MB",
  "GB",
  "TB",
] as const;

export type SizeUnit = (typeof SIZE_UNITS)[number];

/** A size as PBS writes it ("10 MiB") in the box and unit of its editor; "" is unset. */
export function parseSize(value: string | undefined): {
  amount: string;
  unit: SizeUnit;
} {
  const match = /^\s*(\d+(?:\.\d+)?)\s*([A-Za-z]*)\s*$/.exec(value ?? "");
  if (match === null) return { amount: "", unit: "MiB" };
  const unit = SIZE_UNITS.find((u) => u === match[2]) ?? "B";
  return { amount: match[1] ?? "", unit };
}

/** The size PBS is sent; "" when the box is empty (unlimited, or the rate's burst). */
export function joinSize(amount: string, unit: SizeUnit): string {
  const trimmed = amount.trim();
  return trimmed === "" ? "" : `${trimmed} ${unit}`;
}

/** Splits a comma or line separated list, dropping empty entries. */
export function splitList(text: string): string[] {
  return text
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter((s) => s !== "");
}

/** Splits timeframes on newlines and `;`: PBS writes weekday lists with commas (mon,tue 08:00-17:00). */
export function splitTimeframes(text: string): string[] {
  return text
    .split(/[\n;]/)
    .map((s) => s.trim())
    .filter((s) => s !== "");
}
