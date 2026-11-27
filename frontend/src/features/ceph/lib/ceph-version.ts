/**
 * A Ceph daemon's version as Proxmox shows it (Utils.js parse_ceph_version):
 * the short form, else the number in the long one ("ceph version 19.2.3 (…)").
 */
export function cephVersion(daemon: {
  ceph_version_short?: string;
  ceph_version?: string;
}): string | undefined {
  if (
    daemon.ceph_version_short !== undefined &&
    daemon.ceph_version_short !== ""
  )
    return daemon.ceph_version_short;
  return /^ceph.*\sv?(\d+(?:\.\d+)+)/.exec(daemon.ceph_version ?? "")?.[1];
}

/**
 * Proxmox's compare_ceph_versions (Utils.js): dotted numbers compared part by
 * part, a missing part lower. Negative, zero or positive.
 */
export function compareCephVersions(a: string, b: string): number {
  if (a === b) return 0;
  const left = a.split(".");
  const right = b.split(".");
  for (let i = 0; ; i++) {
    const x = left[i];
    const y = right[i];
    if (x === undefined) return y === undefined ? 0 : -1;
    if (y === undefined) return 1;
    const diff = parseInt(x, 10) - parseInt(y, 10);
    if (diff !== 0) return diff;
  }
}
