import type { CephServiceKind } from "../types/ceph";

/** The service type in Ceph's own words: "mon.pve-01", `ceph-mon@pve-01`. */
export const CEPH_SERVICE_TYPE: Record<CephServiceKind, string> = {
  monitors: "mon",
  managers: "mgr",
  mds: "mds",
};
