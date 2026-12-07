/**
 * Splits a typed "server[:port]" the way Proxmox's ESXi editor does
 * (ESXIEdit.js): a bracketed address may carry a port after it, a name or an
 * IPv4 address may carry one after a colon, and a bare IPv6 address has none.
 * `port` is undefined when none was typed; a port outside 1-65535 is `invalid`.
 */
export function splitServerPort(input: string): {
  server: string;
  port?: number;
  invalid?: true;
} {
  const text = input.trim();
  const m =
    /^\[([^\]]+)\](?::(\d+))?$/.exec(text) ??
    (text.split(":").length === 2 ? /^([^:]+):(\d+)$/.exec(text) : null);
  if (m?.[1] === undefined) return { server: text };
  if (m[2] === undefined) return { server: m[1] };
  const port = Number(m[2]);
  if (port < 1 || port > 65535) return { server: m[1], invalid: true };
  return { server: m[1], port };
}
