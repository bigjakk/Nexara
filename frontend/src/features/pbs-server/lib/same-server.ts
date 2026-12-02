import type { PBSServer } from "@/features/backup/types/backup";

/**
 * The other registered servers that are the same PBS as this one: they report
 * the same instance id, which PBS derives from its machine id (4.1.10 and
 * later). A server without an id is nobody's twin.
 */
export function sameServerNames(
  server: PBSServer,
  servers: readonly PBSServer[],
): string[] {
  const id = server.instance_id;
  if (id === undefined || id === "") return [];
  return servers
    .filter((other) => other.id !== server.id && other.instance_id === id)
    .map((other) => other.name);
}
