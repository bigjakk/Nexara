import { fromBase64, toBase64 } from "@/lib/base64-text";
import { splitSegments } from "@/lib/property-string";

/**
 * A notification endpoint's editor as Proxmox draws it (proxmox-widget-toolkit
 * SendmailEditPanel, SmtpEditPanel, GotifyEditPanel, WebhookEditPanel): the form
 * values, and the request each save sends.
 *
 * Secrets are write-only. A read never carries one, so a form starts with every
 * secret empty and a request carries one only when the user typed it. A webhook
 * secret stored on Proxmox is a row with `stored` set and an empty value: it is
 * sent by name alone, which keeps the stored value.
 */

export const ENDPOINT_TYPES = ["sendmail", "smtp", "gotify", "webhook"] as const;
export type EndpointType = (typeof ENDPOINT_TYPES)[number];

export type SmtpMode = "insecure" | "starttls" | "tls";
export type WebhookMethod = "post" | "put" | "get";

export interface NamedValue {
  name: string;
  value: string;
}

/** A webhook secret. `stored`: Proxmox holds one by this name; an empty value then keeps it. */
export interface SecretRow extends NamedValue {
  stored: boolean;
}

export interface EndpointValues {
  enable: boolean;
  comment: string;
  /** Recipients' addresses and Proxmox users, separated by spaces, commas or semicolons. */
  mailto: string;
  mailtoUser: string;
  author: string;
  fromAddress: string;
  server: string;
  /** Empty: Proxmox picks the mode's port. */
  port: string;
  mode: SmtpMode;
  authenticate: boolean;
  username: string;
  /** SMTP password, typed. */
  password: string;
  /** Gotify token, typed. */
  token: string;
  method: WebhookMethod;
  url: string;
  headers: NamedValue[];
  body: string;
  secrets: SecretRow[];
}

/** An endpoint as the single read answers it (api/notify-queries NotifyEndpoint, the fields the form needs). */
export interface EndpointRead {
  disable?: boolean | undefined;
  comment?: string | undefined;
  mailto?: string[] | undefined;
  "mailto-user"?: string[] | undefined;
  author?: string | undefined;
  "from-address"?: string | undefined;
  server?: string | undefined;
  port?: number | undefined;
  mode?: string | undefined;
  username?: string | undefined;
  method?: string | undefined;
  url?: string | undefined;
  header?: string[] | undefined;
  body?: string | undefined;
  secret?: string[] | undefined;
}

export const SMTP_PORTS: Record<SmtpMode, number> = {
  insecure: 25,
  starttls: 587,
  tls: 465,
};

export function newEndpointValues(): EndpointValues {
  return {
    enable: true,
    comment: "",
    mailto: "",
    mailtoUser: "",
    author: "",
    fromAddress: "",
    server: "",
    port: "",
    mode: "tls",
    authenticate: true,
    username: "",
    password: "",
    token: "",
    method: "post",
    url: "",
    headers: [],
    body: "",
    secrets: [],
  };
}

/** Recipients as Proxmox's editor splits them: on whitespace, commas and semicolons. */
export function splitRecipients(text: string): string[] {
  return text.split(/[\s,;]+/).filter((s) => s !== "");
}

function isMode(value: string | undefined): value is SmtpMode {
  return value === "insecure" || value === "starttls" || value === "tls";
}

function isMethod(value: string | undefined): value is WebhookMethod {
  return value === "post" || value === "put" || value === "get";
}

/** A read's header entries, `name=<n>,value=<base64>`, as plain pairs. */
function parsePairs(entries: string[] | undefined): NamedValue[] {
  return (entries ?? []).map((entry) => {
    const parts = splitSegments(entry);
    const get = (key: string) => parts.find((p) => p.key === key)?.value ?? "";
    const raw = get("value");
    return { name: get("name"), value: fromBase64(raw) ?? raw };
  });
}

/** The form's values for a read endpoint. Every secret starts empty. */
export function endpointValuesOf(read: EndpointRead): EndpointValues {
  const blank = newEndpointValues();
  return {
    ...blank,
    enable: read.disable !== true,
    comment: read.comment ?? "",
    mailto: (read.mailto ?? []).join(", "),
    mailtoUser: (read["mailto-user"] ?? []).join(", "),
    author: read.author ?? "",
    fromAddress: read["from-address"] ?? "",
    server: read.server ?? "",
    port: read.port ? String(read.port) : "",
    mode: isMode(read.mode) ? read.mode : "tls",
    authenticate: (read.username ?? "") !== "",
    username: read.username ?? "",
    method: isMethod(read.method) ? read.method : "post",
    url: read.url ?? "",
    headers: parsePairs(read.header),
    body: read.body ? (fromBase64(read.body) ?? read.body) : "",
    secrets: (read.secret ?? []).map((entry) => ({
      name: splitSegments(entry).find((p) => p.key === "name")?.value ?? "",
      value: "",
      stored: true,
    })),
  };
}

// SAFE_ID_REGEX_STR (proxmox-schema api_types.rs) with ENTITY_NAME_SCHEMA's 2 to 32 characters.
const NAME_PATTERN = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/;
// Proxmox.Utils.httpUrlRegex (widget-toolkit Utils.js): a DNS name, an IPv4
// address or a bracketed IPv6 one, an optional port, then a path of anything
// but control characters, so a template such as {{ secrets.key }} fits. The
// bracketed IPv6 address is matched loosely (hex, colons, dots).
const DNS_LABEL = "[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?";
const HOST = `(?:${DNS_LABEL}(?:\\.${DNS_LABEL})*|\\[[0-9a-fA-F:.]+\\])`;
const PORT =
  "(?:[0-9]{1,4}|[1-5][0-9]{4}|6[0-4][0-9]{3}|65[0-4][0-9]{2}|655[0-2][0-9]|6553[0-5])";
const URL_PATTERN = new RegExp(`^https?://${HOST}(?::${PORT})?(?:/[^\\x00-\\x1F\\x7F]*)?$`);

export type EndpointErrorCode =
  | "name"
  | "recipients"
  | "server"
  | "port"
  | "fromAddress"
  | "username"
  | "password"
  | "token"
  | "url"
  | "pairs"
  | "secretValue";

/**
 * Proxmox's own required fields and shapes, as the editors enforce them
 * client-side. Each key is the field, each value a code the dialog words.
 */
export function checkEndpointValues(
  type: EndpointType,
  isCreate: boolean,
  name: string,
  v: EndpointValues,
  /** The URL the form opened with: one that is unchanged is not checked again. */
  openedUrl?: string,
): Partial<Record<EndpointErrorCode, true>> {
  const found: Partial<Record<EndpointErrorCode, true>> = {};
  if (isCreate && (name.length < 2 || name.length > 32 || !NAME_PATTERN.test(name))) {
    found.name = true;
  }
  if (
    (type === "sendmail" || type === "smtp") &&
    splitRecipients(v.mailto).length === 0 &&
    splitRecipients(v.mailtoUser).length === 0
  ) {
    found.recipients = true;
  }
  if (type === "smtp") {
    if (v.server.trim() === "") found.server = true;
    if (v.port.trim() !== "" && !/^[0-9]+$/.test(v.port.trim())) found.port = true;
    else if (v.port.trim() !== "" && (Number(v.port) < 1 || Number(v.port) > 65535))
      found.port = true;
    if (v.fromAddress.trim() === "") found.fromAddress = true;
    if (v.authenticate) {
      if (v.username.trim() === "") found.username = true;
      if (isCreate && v.password === "") found.password = true;
    }
  }
  if (type === "gotify") {
    if (v.server.trim() === "") found.server = true;
    if (isCreate && v.token === "") found.token = true;
  }
  if (type === "webhook") {
    if (v.url.trim() !== openedUrl && !URL_PATTERN.test(v.url.trim())) found.url = true;
    if (v.headers.some((h) => !validPairName(h.name) || h.value === "")) found.pairs = true;
    if (v.secrets.some((s) => !validPairName(s.name))) found.pairs = true;
    if (v.secrets.some((s) => !s.stored && s.value === "")) found.secretValue = true;
  }
  return found;
}

/** A header or secret name: not empty, and nothing that would break the name=..,value=.. entry (a comma, an equals sign or a quote). */
function validPairName(name: string): boolean {
  return name.trim() !== "" && !/[,="]/.test(name);
}

function listsDiffer(a: string[], b: string[]): boolean {
  return a.length !== b.length || a.some((x, i) => x !== b[i]);
}

/** One header or secret as the entry Proxmox takes: `name=<n>,value=<base64>`. */
function entryOf(name: string, value: string): string {
  return `name=${name.trim()},value=${toBase64(value)}`;
}

function smtpAddress(v: EndpointValues): string {
  const port = v.port.trim() === "" ? SMTP_PORTS[v.mode] : Number(v.port);
  return `${v.mode}://${v.server.trim()}:${String(port)}`;
}

/** What a create sends: only the keys that are set. */
export function endpointCreateBody(
  type: EndpointType,
  name: string,
  v: EndpointValues,
): Record<string, unknown> {
  const body: Record<string, unknown> = { name };
  if (v.comment.trim() !== "") body["comment"] = v.comment.trim();
  if (!v.enable) body["disable"] = true;
  const mailto = splitRecipients(v.mailto);
  const mailtoUser = splitRecipients(v.mailtoUser);
  if (type === "sendmail" || type === "smtp") {
    if (mailto.length > 0) body["mailto"] = mailto;
    if (mailtoUser.length > 0) body["mailto-user"] = mailtoUser;
    if (v.author.trim() !== "") body["author"] = v.author.trim();
    if (v.fromAddress.trim() !== "") body["from-address"] = v.fromAddress.trim();
  }
  if (type === "smtp") {
    body["server"] = v.server.trim();
    body["mode"] = v.mode;
    if (v.port.trim() !== "") body["port"] = Number(v.port);
    if (v.authenticate) {
      body["username"] = v.username.trim();
      if (v.password !== "") body["password"] = v.password;
    }
  }
  if (type === "gotify") {
    body["server"] = v.server.trim();
    body["token"] = v.token;
  }
  if (type === "webhook") {
    body["url"] = v.url.trim();
    body["method"] = v.method;
    if (v.headers.length > 0) body["header"] = v.headers.map((h) => entryOf(h.name, h.value));
    if (v.body !== "") body["body"] = toBase64(v.body);
    if (v.secrets.length > 0) body["secret"] = v.secrets.map((s) => entryOf(s.name, s.value));
  }
  return body;
}

/** The settings each kind's update may clear (Proxmox's Deletable*Property). */
const CLEARABLE: Record<EndpointType, readonly string[]> = {
  sendmail: ["author", "comment", "disable", "from-address", "mailto", "mailto-user"],
  smtp: ["author", "comment", "disable", "mailto", "mailto-user", "password", "port", "username"],
  gotify: ["comment", "disable"],
  webhook: ["body", "comment", "disable", "header", "secret"],
};

/**
 * What an update sends: only what changed from `opened`, `delete` for what was
 * cleared, and the digest of the read the form was opened from. A secret goes
 * only if it was typed; a webhook secret kept by name goes without a value.
 */
export function endpointUpdateBody(
  type: EndpointType,
  opened: EndpointValues,
  v: EndpointValues,
  digest: string,
): Record<string, unknown> {
  const body: Record<string, unknown> = {};
  const cleared: string[] = [];
  const clearable = CLEARABLE[type];
  // A setting that was set and is now empty is cleared; one that is set is sent.
  const text = (key: string, was: string, now: string) => {
    if (now === was) return;
    if (now === "") {
      if (clearable.includes(key)) cleared.push(key);
    } else {
      body[key] = now;
    }
  };
  text("comment", opened.comment.trim(), v.comment.trim());
  if (v.enable !== opened.enable) {
    if (v.enable) cleared.push("disable");
    else body["disable"] = true;
  }
  const list = (key: string, was: string, now: string) => {
    const before = splitRecipients(was);
    const after = splitRecipients(now);
    if (!listsDiffer(before, after)) return;
    if (after.length === 0) cleared.push(key);
    else body[key] = after;
  };
  if (type === "sendmail" || type === "smtp") {
    list("mailto", opened.mailto, v.mailto);
    list("mailto-user", opened.mailtoUser, v.mailtoUser);
    text("author", opened.author.trim(), v.author.trim());
  }
  if (type === "sendmail") text("from-address", opened.fromAddress.trim(), v.fromAddress.trim());
  if (type === "smtp") {
    if (v.fromAddress.trim() !== opened.fromAddress.trim())
      body["from-address"] = v.fromAddress.trim();
    if (v.server.trim() !== opened.server.trim()) body["server"] = v.server.trim();
    if (v.mode !== opened.mode) body["mode"] = v.mode;
    if (v.port.trim() !== opened.port.trim()) {
      if (v.port.trim() === "") cleared.push("port");
      else body["port"] = Number(v.port);
    }
    if (!v.authenticate) {
      // Proxmox's editor sends delete=username,password whenever Authenticate is
      // off. Here also when the address moved: the server then has to be told no
      // stored password goes along (the gate in handlers/proxmox_notify.go).
      if (opened.authenticate || smtpAddress(v) !== smtpAddress(opened)) {
        cleared.push("username", "password");
      }
    } else {
      if (v.username.trim() !== opened.username.trim()) body["username"] = v.username.trim();
      if (v.password !== "") body["password"] = v.password;
    }
  }
  if (type === "gotify") {
    if (v.server.trim() !== opened.server.trim()) body["server"] = v.server.trim();
    if (v.token !== "") body["token"] = v.token;
  }
  if (type === "webhook") {
    if (v.url.trim() !== opened.url.trim()) body["url"] = v.url.trim();
    if (v.method !== opened.method) body["method"] = v.method;
    const before = opened.headers.map((h) => entryOf(h.name, h.value));
    const after = v.headers.map((h) => entryOf(h.name, h.value));
    if (listsDiffer(before, after)) {
      if (after.length === 0) cleared.push("header");
      else body["header"] = after;
    }
    if (v.body !== opened.body) {
      if (v.body === "") cleared.push("body");
      else body["body"] = toBase64(v.body);
    }
    const namesChanged = listsDiffer(
      opened.secrets.map((s) => s.name),
      v.secrets.map((s) => s.name),
    );
    if (namesChanged || v.secrets.some((s) => s.value !== "")) {
      if (v.secrets.length === 0) cleared.push("secret");
      else
        body["secret"] = v.secrets.map((s) =>
          s.value === "" ? `name=${s.name.trim()}` : entryOf(s.name, s.value),
        );
    }
  }
  if (cleared.length > 0) body["delete"] = cleared;
  if (Object.keys(body).length > 0) body["digest"] = digest;
  return body;
}

/** Whether an update has anything to send (its digest alone is not a change). */
export function isEmptyUpdate(body: Record<string, unknown>): boolean {
  return Object.keys(body).length === 0;
}

/**
 * The secret Proxmox's server refuses to keep while the address it would be
 * sent to moves (handlers/proxmox_notify.go notifyRedirectRefusal): null when
 * the update is fine as it stands. "password", "token", or "secrets": every
 * stored webhook secret has to be typed again.
 */
export function secretNeeded(
  type: EndpointType,
  opened: EndpointValues,
  v: EndpointValues,
): "password" | "token" | "secrets" | null {
  if (type === "gotify") {
    return v.server.trim() !== opened.server.trim() && v.token === "" ? "token" : null;
  }
  if (type === "smtp") {
    // No Authenticate: the update deletes the stored password instead.
    if (!v.authenticate || v.password !== "") return null;
    return smtpAddress(v) !== smtpAddress(opened) ? "password" : null;
  }
  if (type === "webhook") {
    const kept = v.secrets.some((s) => s.stored && s.value === "");
    if (!kept) return null;
    const touched =
      v.url.trim() !== opened.url.trim() ||
      v.body !== opened.body ||
      listsDiffer(
        opened.headers.map((h) => entryOf(h.name, h.value)),
        v.headers.map((h) => entryOf(h.name, h.value)),
      ) ||
      v.secrets.some((s) => s.value !== "");
    return touched ? "secrets" : null;
  }
  return null;
}
