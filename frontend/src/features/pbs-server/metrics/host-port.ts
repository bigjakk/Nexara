/** A UDP server's `host:port` as PBS stores it, in the two boxes PBS's own window shows. */
export function splitHostPort(value: string): { host: string; port: string } {
  const bracketed = /^\[(.*)\]:(\d*)$/.exec(value);
  if (bracketed) return { host: bracketed[1] ?? "", port: bracketed[2] ?? "" };
  const at = value.lastIndexOf(":");
  if (at < 0 || value.indexOf(":") !== at) return { host: value, port: "" };
  return { host: value.slice(0, at), port: value.slice(at + 1) };
}

/** Joins them back; an IPv6 address is bracketed. */
export function joinHostPort(host: string, port: string): string {
  const h = host.includes(":") ? `[${host}]` : host;
  return `${h}:${port}`;
}
