import { entrySegments } from "./usb-mapping";

/*
 * Cluster directory mappings: the host directories a VM's virtiofs device
 * shares by id (pve-guest-common src/PVE/Mapping/Dir.pm). An entry is
 * node=<n>,path=<absolute path>; the server writes it, and refuses a path that
 * would add a key to it or hand a guest a system directory.
 */

/** One node entry of a directory mapping's `map`. */
export interface DirMappingEntry {
  node: string;
  path: string;
}

export function parseDirMappingEntry(raw: string): DirMappingEntry {
  const entry: DirMappingEntry = { node: "", path: "" };
  for (const s of entrySegments(raw)) {
    if (s.key === "node") entry.node = s.value;
    else if (s.key === "path") entry.path = s.value;
  }
  return entry;
}

export function buildDirMappingEntry(entry: DirMappingEntry): string {
  return `node=${entry.node},path=${entry.path}`;
}

/** The nodes that already have an entry. */
export function dirMappingNodes(map: readonly string[]): Set<string> {
  return new Set(map.map((raw) => parseDirMappingEntry(raw).node));
}

/**
 * The system directories the server refuses as a path (handlers/host_path.go
 * hostSystemRoots): a share would give the guest the whole directory.
 */
const SYSTEM_ROOTS = [
  "/etc",
  "/usr",
  "/bin",
  "/sbin",
  "/lib",
  "/lib64",
  "/root",
  "/boot",
  "/proc",
  "/sys",
  "/dev",
  "/run",
  "/var",
  "/home",
];

/**
 * Why `path` cannot be a mapping's path, or "" — the server's rules, so the
 * form can say so before the request does.
 */
export function dirPathProblem(path: string): string {
  if (!path.startsWith("/") || path === "/") {
    return "Use an absolute path below /, such as /mnt/share.";
  }
  if (/[;,=()]/.test(path)) {
    return "The path cannot contain any of ; , = ( ).";
  }
  // eslint-disable-next-line no-control-regex -- control characters end a config line
  if (/[\u0000-\u001f\u007f]/.test(path) || path !== path.trimEnd()) {
    return "The path cannot hold control characters or end in a space.";
  }
  if (
    path
      .split("/")
      .some((seg, i) => i > 0 && (seg === "" || seg === "." || seg === ".."))
  ) {
    return "Use a clean path: no . or .. parts, doubled or trailing slashes.";
  }
  const root = SYSTEM_ROOTS.find((r) => path === r || path.startsWith(`${r}/`));
  if (root !== undefined) {
    return `Nexara does not share ${root} or anything inside it with a guest.`;
  }
  return "";
}
