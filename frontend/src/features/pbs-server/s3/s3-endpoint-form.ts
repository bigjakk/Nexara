import type { PBSS3Endpoint, PBSS3Save } from "./pbs-s3-queries";

/** ProviderQuirks' values, PBS's own names (proxmox-s3-client). */
export const S3_QUIRKS = [
  "skip-if-none-match-header",
  "delete-objects-via-delete-object",
] as const;

/** The endpoint form's fields, every one text so an empty one is "not set". */
export interface S3FormValues {
  endpoint: string;
  port: string;
  region: string;
  fingerprint: string;
  accessKey: string;
  secretKey: string;
  pathStyle: boolean;
  useNodeProxy: boolean;
  quirks: string[];
  rateIn: string;
  burstIn: string;
  rateOut: string;
  burstOut: string;
  limitActive: string;
  limitPassive: string;
}

/** Which version-gated fields the server takes; one it does not is never sent. */
export interface S3Offers {
  quirks: boolean;
  rateLimits: boolean;
  requestLimits: boolean;
  nodeProxy: boolean;
}

/** The form as it opens: blank for a new endpoint, the endpoint's values for an edit. */
export function s3FormValues(e: PBSS3Endpoint | null): S3FormValues {
  return {
    endpoint: e?.endpoint ?? "",
    port: e?.port === undefined ? "" : String(e.port),
    region: e?.region ?? "",
    fingerprint: e?.fingerprint ?? "",
    accessKey: "",
    secretKey: "",
    pathStyle: e?.["path-style"] === true,
    useNodeProxy: e?.["use-node-proxy"] === true,
    quirks: e?.["provider-quirks"] ?? [],
    rateIn: e?.["rate-in"] ?? "",
    burstIn: e?.["burst-in"] ?? "",
    rateOut: e?.["rate-out"] ?? "",
    burstOut: e?.["burst-out"] ?? "",
    limitActive:
      e?.["limit-active-requests"] === undefined
        ? ""
        : String(e["limit-active-requests"]),
    limitPassive:
      e?.["limit-passive-requests"] === undefined
        ? ""
        : String(e["limit-passive-requests"]),
  };
}

/** PBS's GUI drops the scheme a pasted URL carries (S3ClientEdit.js getValues). */
function bareEndpoint(value: string): string {
  const v = value.trim();
  return v.startsWith("https://") ? v.slice("https://".length) : v;
}

function sameSet(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((x) => b.includes(x));
}

/**
 * What a save sends, as PBS's editor does: a new endpoint sends what is filled
 * in; a change sends only what differs from the open endpoint, clears an
 * emptied field with delete, and sends a key only when one was typed. A field
 * the server's version does not have is left out whatever it holds.
 */
export function buildS3Save(
  values: S3FormValues,
  id: string,
  original: PBSS3Endpoint | null,
  offers: S3Offers,
): PBSS3Save {
  const creating = original === null;
  const was = s3FormValues(original);
  const out: PBSS3Save = { endpoint_id: id };
  const clear: string[] = [];
  const put = (key: string, value: unknown) => {
    (out as unknown as Record<string, unknown>)[key] = value;
  };

  const text = (key: string, now: string, before: string) => {
    const value = now.trim();
    if (value === before) return;
    if (value === "") clear.push(key);
    else put(key, value);
  };
  const count = (key: string, now: string, before: string) => {
    const value = now.trim();
    if (value === before) return;
    const n = Number.parseInt(value, 10);
    if (value === "" || Number.isNaN(n)) clear.push(key);
    else put(key, n);
  };
  const flag = (key: string, now: boolean, before: boolean) => {
    if (now === before) return;
    if (now) put(key, true);
    else clear.push(key);
  };

  const endpoint = bareEndpoint(values.endpoint);
  if (creating || endpoint !== was.endpoint) out.endpoint = endpoint;
  text("region", values.region, was.region);
  text("fingerprint", values.fingerprint, was.fingerprint);
  count("port", values.port, was.port);
  flag("path-style", values.pathStyle, was.pathStyle);
  if (values.accessKey !== "") out["access-key"] = values.accessKey;
  if (values.secretKey !== "") out["secret-key"] = values.secretKey;
  if (offers.quirks && !sameSet(values.quirks, was.quirks)) {
    if (values.quirks.length === 0) clear.push("provider-quirks");
    else out["provider-quirks"] = values.quirks;
  }
  if (offers.rateLimits) {
    text("rate-in", values.rateIn, was.rateIn);
    text("burst-in", values.burstIn, was.burstIn);
    text("rate-out", values.rateOut, was.rateOut);
    text("burst-out", values.burstOut, was.burstOut);
  }
  if (offers.requestLimits) {
    count("limit-active-requests", values.limitActive, was.limitActive);
    count("limit-passive-requests", values.limitPassive, was.limitPassive);
  }
  if (offers.nodeProxy) {
    flag("use-node-proxy", values.useNodeProxy, was.useNodeProxy);
  }
  if (clear.length > 0) out.delete = clear;
  if (original !== null) out.save_token = original.save_token;
  return out;
}

/**
 * The settings that decide where the stored keys are sent or how the connection
 * is vouched for: Nexara's server refuses a change to any of them, or a
 * clearing of one, without new access and secret keys.
 */
const REDIRECT_KEYS = [
  "endpoint",
  "port",
  "region",
  "path-style",
  "fingerprint",
  "use-node-proxy",
] as const;

/**
 * Whether a save of an existing endpoint needs both keys entered again: the
 * stored access key id is as much the endpoint's as the secret.
 */
export function s3NeedsKeys(save: PBSS3Save): boolean {
  if (save["secret-key"] !== undefined && save["access-key"] !== undefined) {
    return false;
  }
  return REDIRECT_KEYS.some(
    (key) => key in save || (save.delete ?? []).includes(key),
  );
}
