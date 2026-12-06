import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  useNodePCIDevices as useStoredPCIDevices,
  useClusterNodes,
} from "../../api/cluster-queries";
import {
  useNodePCIDevices as useLivePCIDevices,
  type NodePCIDevice,
} from "../../../vms/api/vm-queries";
import { NoValue } from "./StateText";

/** One row of the table, from either list. */
interface PCIRow {
  key: string;
  address: string;
  iommu: number;
  vendor: string;
  device: string;
  /** Live only: the subsystem's names, whether it offers mediated devices, its SR-IOV link. */
  subsystem?: string;
  mdev?: boolean;
  sriov?: string;
}

/** An SR-IOV virtual function names its physical function; a physical one counts its functions. */
function sriovText(d: NodePCIDevice): string | undefined {
  if (d.physfn) return `VF of ${d.physfn}`;
  const n = Object.keys(d.virtfns ?? {}).length;
  return n > 0 ? `${String(n)} ${n === 1 ? "VF" : "VFs"}` : undefined;
}

function liveRow(d: NodePCIDevice): PCIRow {
  return {
    key: d.id,
    address: d.id,
    iommu: d.iommugroup,
    vendor: d.vendor_name || d.vendor,
    device: d.device_name || d.device,
    subsystem: [d.subsystem_vendor_name, d.subsystem_device_name]
      .filter((x) => x !== undefined && x !== "")
      .join(" "),
    mdev: d.mdev === true,
    ...(sriovText(d) !== undefined && { sriov: sriovText(d) as string }),
  };
}

export function PCIDevicesTab({
  clusterId,
  nodeId,
}: {
  clusterId: string;
  nodeId: string;
}) {
  // Online, the list is Proxmox's, read live as its PCI selectors read it,
  // with the subsystem, mediated-device and SR-IOV columns; offline, the
  // devices last collected. The other query gets an empty id and stays idle.
  // Neither is read until the node list says which the node is.
  const nodesQuery = useClusterNodes(clusterId);
  const node = nodesQuery.data?.find((n) => n.id === nodeId);
  const online = node?.status === "online";
  const liveQuery = useLivePCIDevices(clusterId, online ? node.name : "");
  const storedQuery = useStoredPCIDevices(
    clusterId,
    node !== undefined && !online ? nodeId : "",
  );
  const pciQuery =
    node === undefined ? nodesQuery : online ? liveQuery : storedQuery;
  const pciDevices: PCIRow[] | undefined = online
    ? liveQuery.data?.map(liveRow)
    : node === undefined
      ? undefined
      : storedQuery.data?.map((d) => ({
          key: d.id,
          address: d.pci_id,
          iommu: d.iommu_group,
          vendor: d.vendor_name || d.vendor,
          device: d.device_name || d.device,
        }));
  const count = pciDevices?.length ?? 0;

  // The panel and its title are outside the branch, as in ServicesTab: a
  // failure has to read as this section failing, not as the section not being
  // there.
  return (
    <Panel
      flush
      title="PCI devices"
      aside={
        count > 0
          ? `${String(count)} ${count === 1 ? "device" : "devices"}`
          : undefined
      }
    >
      {!pciDevices || pciDevices.length === 0 ? (
        <div className="px-[18px] pb-1">
          <QueryStateNotice
            query={pciQuery}
            subject="this node's PCI devices"
            empty="No PCI devices found."
            skeletonClassName="h-48 w-full"
          />
        </div>
      ) : (
        <Table className="whitespace-nowrap">
          <TableHeader>
            <TableRow>
              <TableHead>PCI ID</TableHead>
              <TableHead>IOMMU group</TableHead>
              <TableHead>Vendor</TableHead>
              <TableHead>Device</TableHead>
              {online && (
                <>
                  <TableHead>Subsystem</TableHead>
                  <TableHead>Mediated devices</TableHead>
                  <TableHead>SR-IOV</TableHead>
                </>
              )}
            </TableRow>
          </TableHeader>
          <TableBody>
            {pciDevices.map((d) => (
              <TableRow key={d.key}>
                <TableCell className="whitespace-nowrap font-mono text-[13px]">
                  {d.address}
                </TableCell>
                <TableCell className="tabular-nums">
                  {d.iommu >= 0 ? String(d.iommu) : <NoValue />}
                </TableCell>
                <TableCell className="text-muted-foreground">
                  {d.vendor || <NoValue />}
                </TableCell>
                <TableCell>{d.device || <NoValue />}</TableCell>
                {online && (
                  <>
                    <TableCell className="text-muted-foreground">
                      {d.subsystem || <NoValue />}
                    </TableCell>
                    <TableCell>{d.mdev ? "Yes" : "No"}</TableCell>
                    <TableCell>{d.sriov ?? <NoValue />}</TableCell>
                  </>
                )}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </Panel>
  );
}
