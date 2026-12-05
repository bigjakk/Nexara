import type {
  ACMEPlugin,
  ACMEPluginUpdate,
} from "@/features/acme/api/acme-queries";

/** Proxmox's validation delay when none is stored (ACMEPluginEdit.js delete_if_default). */
export const DEFAULT_VALIDATION_DELAY = 30;

export interface PluginEditValues {
  api: string;
  /** The delay as typed; empty means Proxmox's default. */
  delay: string;
  /** The provider's credential fields as typed; empty fields are left out. */
  dataFields: Record<string, string>;
  /** KEY=VALUE lines typed for a provider whose schema lists no fields. */
  rawData: string;
}

/** The credentials as one KEY=VALUE per line, or "" when none were entered. */
export function pluginDataString(
  values: Pick<PluginEditValues, "dataFields" | "rawData">,
): string {
  const fromFields = Object.entries(values.dataFields)
    .filter(([, v]) => v.length > 0)
    .map(([k, v]) => `${k}=${v}`);
  const fromRaw = values.rawData
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line.indexOf("=") > 0);
  return [...fromFields, ...fromRaw].join("\n");
}

/**
 * Whether the edit moves the stored credentials to another provider without
 * entering new ones: the server refuses that, so Save is held.
 */
export function needsPluginData(
  stored: Pick<ACMEPlugin, "api">,
  values: PluginEditValues,
): boolean {
  return values.api !== (stored.api ?? "") && pluginDataString(values) === "";
}

/**
 * The PUT body: only what changed, the save token, and a delay emptied or set
 * to Proxmox's default as `delete`. Credentials go only when re-entered, as the
 * whole set. Null when nothing changed.
 */
export function pluginUpdateBody(
  stored: ACMEPlugin,
  values: PluginEditValues,
  digest: string,
): ACMEPluginUpdate | null {
  const body: ACMEPluginUpdate = {};
  if (values.api !== "" && values.api !== (stored.api ?? "")) {
    body.api = values.api;
  }
  const data = pluginDataString(values);
  if (data !== "") body.data = data;
  const delay = parseInt(values.delay, 10);
  const stays = Number.isNaN(delay) || delay === DEFAULT_VALIDATION_DELAY;
  const storedDelay = stored["validation-delay"];
  if (stays) {
    if (storedDelay !== undefined) body.delete = ["validation-delay"];
  } else if (delay !== storedDelay) {
    body["validation-delay"] = delay;
  }
  if (Object.keys(body).length === 0) return null;
  if (digest !== "") body.digest = digest;
  return body;
}
