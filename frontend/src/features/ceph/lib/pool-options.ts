import { checkInteger } from "@/lib/field-checks";
import { settle } from "@/lib/settle";
import type { CephPoolStatus, UpdatePoolRequest } from "../types/ceph";

/**
 * A pool's settings as the pool dialogs' fields hold them, as typed. The
 * target size is in GiB, the unit Proxmox's pool window shows it in.
 */
export interface PoolForm {
  size: string;
  minSize: string;
  pgNum: string;
  pgNumMin: string;
  autoscaleMode: string;
  crushRule: string;
  targetRatio: string;
  targetSizeGiB: string;
}

/** A field's message, by field; a field with none passes. */
export type PoolFormErrors = Partial<Record<keyof PoolForm, string>>;

const GIB = 1024 ** 3;

/** The form a pool's status read fills in (Pool.js setValues). */
export function poolFormFromStatus(status: CephPoolStatus): PoolForm {
  return {
    size: String(status.size),
    minSize: String(status.min_size),
    pgNum: String(status.pg_num),
    pgNumMin: optional(status.pg_num_min),
    autoscaleMode: status.pg_autoscale_mode ?? "",
    crushRule: status.crush_rule_name ?? "",
    targetRatio: optional(status.target_size_ratio),
    targetSizeGiB:
      status.target_size === undefined
        ? ""
        : String(Number((status.target_size / GIB).toFixed(3))),
  };
}

function optional(value: number | undefined): string {
  return value === undefined ? "" : String(value);
}

/** A number field's value, null when empty; NaN when it is no number. */
function numberOf(text: string): number | null {
  const trimmed = text.trim();
  return trimmed === "" ? null : Number(trimmed);
}

/**
 * The update body: only what the dialog changed, diffed against the status
 * read it opened with. As Proxmox's window does, an emptied target is sent as
 * 0, which clears it, while an emptied Min. # of PGs is not sent. An erasure
 * pool's size and rule are fixed by its profile and never sent.
 */
export function changedPoolOptions(
  was: PoolForm,
  now: PoolForm,
  erasure: boolean,
): UpdatePoolRequest {
  const body: UpdatePoolRequest = {};
  const integer = (key: keyof PoolForm) =>
    settle(numberOf(was[key]), numberOf(now[key]));
  const text = (key: keyof PoolForm) =>
    settle(was[key].trim() || null, now[key].trim() || null);

  const size = integer("size");
  if (!erasure && size.kind === "set") body.size = size.value;
  const minSize = integer("minSize");
  if (minSize.kind === "set") body.min_size = minSize.value;
  const pgNum = integer("pgNum");
  if (pgNum.kind === "set") body.pg_num = pgNum.value;
  const pgNumMin = integer("pgNumMin");
  if (pgNumMin.kind === "set") body.pg_num_min = pgNumMin.value;
  const mode = text("autoscaleMode");
  if (mode.kind === "set") body.pg_autoscale_mode = mode.value;
  const rule = text("crushRule");
  if (!erasure && rule.kind === "set") body.crush_rule_name = rule.value;

  const ratio = integer("targetRatio");
  if (ratio.kind === "set") body.target_size_ratio = ratio.value;
  if (ratio.kind === "clear") body.target_size_ratio = 0;
  const target = integer("targetSizeGiB");
  if (target.kind === "set") {
    body.target_size = String(Math.floor(target.value * GIB));
  }
  if (target.kind === "clear") body.target_size = "0";
  return body;
}

/**
 * Each field against Proxmox's pool window: Size 2-7, Min. Size 1-7, # of
 * PGs 1-32768, Min. # of PGs 0-32768, and the targets 0 or more. Ceph
 * refuses a min_size above the size on a replicated pool. With `was`, a field
 * still as it opened is not checked: Edit sends only what changed.
 */
export function checkPoolForm(
  form: PoolForm,
  erasure: boolean,
  was?: PoolForm,
): PoolFormErrors {
  const errors: PoolFormErrors = {};
  const untouched = (key: keyof PoolForm) =>
    was !== undefined && was[key].trim() === form[key].trim();
  const integer = (key: keyof PoolForm, min: number, max: number) => {
    if (untouched(key)) return;
    if (form[key].trim() === "" && key !== "pgNumMin") {
      errors[key] = "Required.";
      return;
    }
    const checked = checkInteger(form[key], min, max);
    if (!checked.ok) errors[key] = checked.error;
  };
  const decimal = (key: keyof PoolForm) => {
    if (untouched(key)) return;
    const value = numberOf(form[key]);
    if (value !== null && !(value >= 0)) errors[key] = "Enter 0 or more.";
  };

  if (!erasure) integer("size", 2, 7);
  integer("minSize", 1, 7);
  integer("pgNum", 1, 32768);
  integer("pgNumMin", 0, 32768);
  decimal("targetRatio");
  decimal("targetSizeGiB");

  const size = numberOf(form.size);
  const minSize = numberOf(form.minSize);
  if (
    !erasure &&
    errors.minSize === undefined &&
    size !== null &&
    minSize !== null &&
    minSize > size &&
    !(untouched("size") && untouched("minSize"))
  ) {
    errors.minSize = "Ceph refuses a min. size above the size.";
  }
  return errors;
}

/**
 * The min. size Proxmox's window moves to when the size changes: half the
 * size, rounded, unless that is 1 (Pool.js sizeChange).
 */
export function suggestedMinSize(sizeText: string): string | undefined {
  const size = numberOf(sizeText);
  if (size === null || !Number.isInteger(size)) return undefined;
  const half = Math.round(size / 2);
  return half > 1 ? String(half) : undefined;
}

/** Proxmox's two min. size hints (Pool.js), or undefined for none. */
export function minSizeWarning(
  sizeText: string,
  minSizeText: string,
): string | undefined {
  const size = numberOf(sizeText);
  const minSize = numberOf(minSizeText);
  if (minSize === null || size === null) return undefined;
  if (minSize === 1) {
    return "A min. size of 1 is not recommended and can lead to data loss.";
  }
  if (minSize < size / 2 && minSize !== size) {
    return "A min. size below half the size can lead to data loss, incomplete PGs or unfound objects.";
  }
  return undefined;
}
