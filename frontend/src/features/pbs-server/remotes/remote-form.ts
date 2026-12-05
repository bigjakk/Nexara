import { joinHostPort, splitHostPort } from "../metrics/host-port";
import type { PBSRemoteRead, PBSRemoteSave } from "./pbs-remote-queries";

/** The remote form's fields, every one text so an empty one is "not set". */
export interface RemoteFormValues {
  /** `host[:port]` as PBS's window shows it; an IPv6 address is bracketed. */
  host: string;
  authId: string;
  password: string;
  fingerprint: string;
  comment: string;
  useNodeProxy: boolean;
}

/** PBS's default port, left out of what the list shows. */
export const DEFAULT_REMOTE_PORT = 8007;

/** The form as it opens: blank for a new remote, the remote's values for an edit. */
export function remoteFormValues(r: PBSRemoteRead | null): RemoteFormValues {
  const port = r?.port;
  return {
    host:
      r === null
        ? ""
        : port === undefined
          ? r.host
          : joinHostPort(r.host, String(port)),
    authId: r?.["auth-id"] ?? "",
    password: "",
    fingerprint: r?.fingerprint ?? "",
    comment: r?.comment ?? "",
    useNodeProxy: r?.["use-node-proxy"] === true,
  };
}

/** `host`, `host:port` or `[v6]:port` as the host box takes it. */
function hostAndPort(value: string): { host: string; port: number | null } {
  let v = value.trim();
  if (v.startsWith("[") && v.endsWith("]")) v = v.slice(1, -1);
  // A bare IPv6 address has several colons and no port.
  const { host, port } =
    v.includes(":") &&
    !v.startsWith("[") &&
    v.indexOf(":") !== v.lastIndexOf(":")
      ? { host: v, port: "" }
      : splitHostPort(v);
  const n = Number.parseInt(port, 10);
  return { host, port: port === "" || Number.isNaN(n) ? null : n };
}

/**
 * What a save sends, as PBS's editor does: a new remote sends what is filled in;
 * a change sends only what differs from the open remote, clears an emptied
 * Fingerprint, Comment or port with delete, and sends the password only when one
 * was typed. Use node proxy is sent only where the server has it (`nodeProxy`).
 */
export function buildRemoteSave(
  values: RemoteFormValues,
  name: string,
  original: PBSRemoteRead | null,
  nodeProxy: boolean,
): PBSRemoteSave {
  const was = remoteFormValues(original);
  const out: PBSRemoteSave = { name };
  const clear: string[] = [];

  const now = hostAndPort(values.host);
  const before = hostAndPort(was.host);
  if (original === null || now.host !== before.host) out.host = now.host;
  if (now.port !== before.port) {
    if (now.port === null) clear.push("port");
    else out.port = now.port;
  }
  if (original === null || values.authId.trim() !== was.authId) {
    out["auth-id"] = values.authId.trim();
  }
  if (values.password !== "") out.password = values.password;
  for (const [key, field] of [
    ["fingerprint", "fingerprint"],
    ["comment", "comment"],
  ] as const) {
    const value = values[field].trim();
    if (value === was[field]) continue;
    if (value === "") clear.push(key);
    else out[key] = value;
  }
  if (nodeProxy && values.useNodeProxy !== was.useNodeProxy) {
    if (values.useNodeProxy) out["use-node-proxy"] = true;
    else clear.push("use-node-proxy");
  }
  if (clear.length > 0) out.delete = clear;
  if (original !== null) out.save_token = original.save_token;
  return out;
}

/** Where the stored password is sent: Nexara's server refuses these without a new one. */
const REDIRECT_KEYS = [
  "host",
  "port",
  "fingerprint",
  "use-node-proxy",
] as const;

/** Whether a save of an existing remote needs the password entered again. */
export function remoteNeedsPassword(save: PBSRemoteSave): boolean {
  if (save.password !== undefined) return false;
  return REDIRECT_KEYS.some(
    (key) => key in save || (save.delete ?? []).includes(key),
  );
}
