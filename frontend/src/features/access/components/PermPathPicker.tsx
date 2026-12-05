import { useMemo } from "react";

import { Input } from "@/components/ui/input";
import {
  useCluster,
  useClusterNodes,
  useClusterStorage,
  useClusterVMs,
} from "@/features/clusters/api/cluster-queries";
import { useSDNZones } from "@/features/networks/api/network-queries";
import { useResourcePools } from "@/features/pools/api/pool-queries";

import { permPathOptions } from "../lib/perm-paths";

interface Props {
  clusterId: string;
  id: string;
  value: string;
  onChange: (path: string) => void;
  placeholder?: string;
}

/**
 * The path field of Add permission: Proxmox's own path list (PermPathStore.js)
 * built from the cluster's nodes, guests, storages, pools and SDN zones, offered
 * as suggestions. Typing stays free, as in Proxmox: a path it does not list, a
 * nested pool, is still a path.
 */
export function PermPathPicker({
  clusterId,
  id,
  value,
  onChange,
  placeholder,
}: Props) {
  const release = useCluster(clusterId).data?.pve_version ?? "";
  const nodes = useClusterNodes(clusterId).data;
  const vms = useClusterVMs(clusterId).data;
  const storage = useClusterStorage(clusterId).data;
  const pools = useResourcePools(clusterId).data;
  const zones = useSDNZones(clusterId).data;

  const options = useMemo(
    () =>
      permPathOptions({
        release,
        nodes: nodes ?? [],
        vmids: (vms ?? []).map((v) => v.vmid),
        storages: (storage ?? []).map((s) => s.storage),
        pools: (pools ?? []).map((p) => p.poolid),
        zones: (zones ?? []).map((z) => z.zone),
      }),
    [release, nodes, vms, storage, pools, zones],
  );

  const listId = `${id}-paths`;
  return (
    <>
      <Input
        id={id}
        list={listId}
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
        placeholder={placeholder}
        autoComplete="off"
        required
      />
      <datalist id={listId}>
        {options.map((path) => (
          <option key={path} value={path} />
        ))}
      </datalist>
    </>
  );
}
