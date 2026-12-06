import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";

import { makeNode } from "@/test/cluster.fixtures";
import { listOf, stubApi } from "@/test/fetch-stub";
import { renderWithProviders } from "@/test/test-utils";
import { PCIDevicesTab } from "./NodePCIDevicesTab";

afterEach(() => {
  vi.unstubAllGlobals();
});

const NODES = "/api/v1/clusters/c1/nodes";
const LIVE = `${NODES}/pve-01/hardware/pci`;
const STORED = `${NODES}/n1/pci-devices`;

const liveDevice = {
  id: "0000:01:00.1",
  class: "0x020000",
  device_name: "Ethernet Controller",
  vendor_name: "Vendor One",
  device: "0x1234",
  vendor: "0x8086",
  iommugroup: 7,
  subsystem_vendor_name: "Board Maker",
  subsystem_device_name: "Dual Port",
  mdev: true,
  physfn: "0000:01:00.0",
};
const storedDevice = {
  id: "row1",
  pci_id: "0000:02:00.0",
  class: "",
  device_name: "Stored Controller",
  vendor_name: "Vendor Two",
  device: "",
  vendor: "",
  iommu_group: 3,
  subsystem_device: "",
  subsystem_vendor: "",
};

// Online the table is Proxmox's live list with its Subsystem, Mediated devices
// and SR-IOV columns; offline it is the devices last collected, without them.
it.each([
  {
    status: "online",
    cells: ["0000:01:00.1", "Board Maker Dual Port", "VF of 0000:01:00.0"],
    reads: [LIVE],
    columns: true,
  },
  {
    status: "offline",
    cells: ["0000:02:00.0", "Stored Controller"],
    reads: [STORED],
    columns: false,
  },
])("reads the $status node's list", async ({ status, cells, columns }) => {
  const stub = stubApi({
    [NODES]: listOf([makeNode({ id: "n1", name: "pve-01", status })]),
    [LIVE]: listOf([liveDevice]),
    [STORED]: listOf([storedDevice]),
  });
  renderWithProviders(<PCIDevicesTab clusterId="c1" nodeId="n1" />);
  for (const text of cells) await screen.findByText(text);
  expect(screen.queryByText("SR-IOV") !== null).toBe(columns);
  expect(stub.sent.filter((r) => r === `GET ${LIVE}`)).toHaveLength(
    columns ? 1 : 0,
  );
  expect(stub.sent.filter((r) => r === `GET ${STORED}`)).toHaveLength(
    columns ? 0 : 1,
  );
});
