/** A directory's plain ports, and the TLS port beside each: LDAP and the Global Catalog. */
const TLS_PORT_OF: Record<string, string> = { "389": "636", "3268": "3269" };

export interface LDAPPortMismatch {
  scheme: string;
  port: string;
  /** The port the scheme normally goes with. */
  expected: string;
}

/**
 * An LDAP URL whose scheme and port do not belong together, such as ldaps:// with port 389, which
 * a directory answers by closing the connection; null when they do, or the port is no usual one.
 */
export function ldapPortMismatch(url: string): LDAPPortMismatch | null {
  const [, scheme = "", port = ""] =
    /^(ldaps?):\/\/[^/]*:(\d+)\/?$/.exec(url.trim()) ?? [];
  const expected =
    scheme === "ldaps"
      ? TLS_PORT_OF[port]
      : Object.keys(TLS_PORT_OF).find((plain) => TLS_PORT_OF[plain] === port);
  return expected === undefined ? null : { scheme, port, expected };
}
