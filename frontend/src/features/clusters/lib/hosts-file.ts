/**
 * The lines of an /etc/hosts text that decide where a cluster member or the
 * host itself resolves: a loopback address, or a name that is a member's or
 * under it (its FQDN). Normalised, sorted; the server applies the same rule to
 * ask for manage:cluster (handlers/node_hosts_guard.go).
 */
const LOCAL_NAMES = [
  "localhost",
  "localhost.localdomain",
  "ip6-localhost",
  "ip6-loopback",
];

function sensitiveLines(text: string, members: string[]): string[] {
  const names = members.map((m) => m.toLowerCase());
  return text
    .split("\n")
    .map((line) => line.replace(/#.*/, "").trim().split(/\s+/))
    .filter((f) => f.length >= 2 && f[0] !== "")
    .filter(
      (f) =>
        /^127\./.test(f[0] ?? "") ||
        f[0] === "::1" ||
        f.slice(1).some((n) => {
          const name = n.toLowerCase().replace(/\.$/, "");
          if (LOCAL_NAMES.includes(name)) return true;
          return names.some((m) => name === m || name.startsWith(`${m}.`));
        }),
    )
    .map((f) => f.join(" "))
    .sort();
}

/** Whether the edit adds, removes or changes such a line. */
export function hostsTouchMembers(
  before: string,
  after: string,
  members: string[],
): boolean {
  return (
    sensitiveLines(before, members).join("\n") !==
    sensitiveLines(after, members).join("\n")
  );
}
