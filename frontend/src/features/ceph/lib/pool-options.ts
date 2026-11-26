import { ApiClientError } from "@/lib/api-client";
import { checkInteger } from "@/lib/field-checks";
import { settle } from "@/lib/settle";
import type {
  CephPoolDefaults,
  CephPoolStatus,
  CreatePoolRequest,
  UpdatePoolRequest,
} from "../types/ceph";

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

/**
 * A new pool's form, as Proxmox's Create window starts: the cluster's default
 * size and min. size (3 and 2 when there are none, or they could not be
 * read), the autoscaler on and 128 PGs. The rule is the first one once the
 * rules load.
 */
export function newPoolForm(defaults: CephPoolDefaults | undefined): PoolForm {
  return {
    size: String(defaults?.size ?? 3),
    minSize: String(defaults?.min_size ?? 2),
    pgNum: "128",
    pgNumMin: "",
    autoscaleMode: "on",
    crushRule: "",
    targetRatio: "",
    targetSizeGiB: "",
  };
}

/** The create body; an empty optional field is left out. */
export function createPoolRequest(
  name: string,
  form: PoolForm,
  addStorage: boolean,
): CreatePoolRequest {
  const body: CreatePoolRequest = {
    name,
    size: Number(form.size.trim()),
    min_size: Number(form.minSize.trim()),
    pg_num: Number(form.pgNum.trim()),
    pg_autoscale_mode: form.autoscaleMode,
  };
  if (form.crushRule.trim() !== "")
    body.crush_rule_name = form.crushRule.trim();
  if (addStorage) body.add_storages = true;
  const pgNumMin = numberOf(form.pgNumMin);
  if (pgNumMin !== null) body.pg_num_min = pgNumMin;
  const ratio = numberOf(form.targetRatio);
  if (ratio !== null) body.target_size_ratio = ratio;
  const target = numberOf(form.targetSizeGiB);
  if (target !== null) body.target_size = String(Math.floor(target * GIB));
  return body;
}

/**
 * Proxmox's storage ID rule, which a pool added as storage is held to
 * (createpool, parse_storage_id in pve-common): two characters or more, a
 * letter first, a letter or digit last, letters, digits, "-", "_" and "."
 * between.
 */
export function checkStorageID(name: string): string | undefined {
  return /^[a-z][a-z0-9\-_.]*[a-z0-9]$/i.test(name)
    ? undefined
    : "Added as storage, the name must be a storage ID: a letter first, a letter or digit last, and letters, digits, -, _ or . between.";
}

/**
 * What to do about Proxmox's 403 for a storage the token may not add or
 * remove: Add as Storage, and a destroy's storage removal, need
 * Datastore.Allocate on /storage.
 */
export function storageAllocateHint(
  error: unknown,
  untick: string,
): string | undefined {
  return error instanceof ApiClientError &&
    error.status === 403 &&
    error.message.includes("Datastore.Allocate")
    ? `Untick ${untick}, or grant the token Datastore.Allocate on /storage.`
    : undefined;
}
