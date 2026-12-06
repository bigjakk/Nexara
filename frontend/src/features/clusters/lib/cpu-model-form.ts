import type { CPUFlagStates } from "@/features/vms/components/hardware/CPUFlagsField";

/**
 * The custom CPU model editor's rules, from Proxmox's CPUTypeEdit.js and the
 * schema of qemu-server's CPUConfig.pm ($cpu_fmt). guest-phys-bits and level
 * have no field, as in Proxmox's editor: an edit leaves them as they are.
 */

/** A model as the listing returns it; absent properties are not set. */
export interface CustomCPUModel {
  cputype: string;
  "reported-model": string;
  hidden?: boolean;
  "hv-vendor-id"?: string;
  flags?: string;
  "guest-phys-bits"?: number;
  "phys-bits"?: string;
  level?: number;
  digest: string;
}

export interface CPUModelValues {
  name: string;
  reportedModel: string;
  hvVendorId: string;
  hidden: boolean;
  /** "" (not set), "host" or 8 to 64. */
  physBits: string;
  flags: CPUFlagStates;
}

/** The name without Proxmox's optional prefix. */
export function bareModelName(cputype: string): string {
  return cputype.replace(/^custom-/, "");
}

export function parseModelFlags(raw: string | undefined): CPUFlagStates {
  const out: CPUFlagStates = {};
  for (const part of (raw ?? "").split(";")) {
    const f = part.trim();
    if (f.startsWith("+")) out[f.slice(1)] = "on";
    else if (f.startsWith("-")) out[f.slice(1)] = "off";
  }
  return out;
}

/** Sorted, so an unchanged selection rebuilds to the same string. */
export function buildModelFlags(states: CPUFlagStates): string {
  return Object.keys(states)
    .sort()
    .map((n) => (states[n] === "on" ? "+" : "-") + n)
    .join(";");
}

export function newModelValues(): CPUModelValues {
  return {
    name: "",
    reportedModel: "",
    hvVendorId: "",
    hidden: false,
    physBits: "",
    flags: {},
  };
}

export function modelValuesOf(m: CustomCPUModel): CPUModelValues {
  return {
    name: bareModelName(m.cputype),
    reportedModel: m["reported-model"],
    hvVendorId: m["hv-vendor-id"] ?? "",
    hidden: m.hidden === true,
    physBits: m["phys-bits"] ?? "",
    flags: parseModelFlags(m.flags),
  };
}

/** Field errors by key; empty when the values can be sent. */
export function checkModelValues(
  v: CPUModelValues,
  creating: boolean,
): Partial<
  Record<"name" | "reportedModel" | "hvVendorId" | "physBits", string>
> {
  const errors: ReturnType<typeof checkModelValues> = {};
  if (creating) {
    const bare = bareModelName(v.name.trim());
    if (bare.length > 40 || !/^[A-Za-z][A-Za-z0-9_-]+$/.test(bare))
      errors.name =
        "Start with a letter, then letters, digits, - or _: at least 2 characters, at most 40.";
  }
  if (v.reportedModel.trim() === "")
    errors.reportedModel = "Choose the model this one is based on.";
  if (v.hvVendorId !== "" && !/^[a-zA-Z0-9]{1,12}$/.test(v.hvVendorId))
    errors.hvVendorId = "1 to 12 letters or digits.";
  if (
    v.physBits !== "" &&
    v.physBits !== "host" &&
    !(/^\d{1,2}$/.test(v.physBits) && +v.physBits >= 8 && +v.physBits <= 64)
  )
    errors.physBits = "A number from 8 to 64, or host.";
  return errors;
}

/** The create body: what is set, never an empty value. */
export function modelCreateBody(v: CPUModelValues): Record<string, unknown> {
  const flags = buildModelFlags(v.flags);
  return {
    cputype: v.name.trim(),
    "reported-model": v.reportedModel.trim(),
    ...(v.hvVendorId !== "" ? { "hv-vendor-id": v.hvVendorId } : {}),
    ...(v.hidden ? { hidden: true } : {}),
    ...(v.physBits !== "" ? { "phys-bits": v.physBits } : {}),
    ...(flags !== "" ? { flags } : {}),
  };
}

/**
 * The update body: only what moved from `opened`, a property that was set and
 * is now empty named in delete (reported-model is never), and the digest of
 * the listing the form was read from. null when nothing moved.
 */
export function modelUpdateBody(
  opened: CustomCPUModel,
  v: CPUModelValues,
): Record<string, unknown> | null {
  const was = modelValuesOf(opened);
  const body: Record<string, unknown> = {};
  const remove: string[] = [];
  if (v.reportedModel.trim() !== was.reportedModel)
    body["reported-model"] = v.reportedModel.trim();
  if (v.hvVendorId !== was.hvVendorId) {
    if (v.hvVendorId === "") remove.push("hv-vendor-id");
    else body["hv-vendor-id"] = v.hvVendorId;
  }
  if (v.hidden !== was.hidden) {
    if (v.hidden) body["hidden"] = true;
    else remove.push("hidden");
  }
  if (v.physBits !== was.physBits) {
    if (v.physBits === "") remove.push("phys-bits");
    else body["phys-bits"] = v.physBits;
  }
  const flags = buildModelFlags(v.flags);
  if (flags !== buildModelFlags(was.flags)) {
    if (flags === "") remove.push("flags");
    else body["flags"] = flags;
  }
  if (Object.keys(body).length === 0 && remove.length === 0) return null;
  if (remove.length > 0) body["delete"] = remove;
  body["digest"] = opened.digest;
  return body;
}
