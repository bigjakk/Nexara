import { describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";

import { OSDTable } from "./OSDTable";
import type { CephOSD } from "../types/ceph";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

function osd(id: number, extra: Partial<CephOSD>): CephOSD {
  return {
    id,
    name: `osd.${String(id)}`,
    host: "pve-01",
    up: 1,
    in: 1,
    status: "up",
    crush_weight: 0.5,
    ...extra,
  };
}

function rowOf(name: string): HTMLElement {
  const row = screen.getByText(name).closest("tr");
  if (!(row instanceof HTMLElement)) throw new Error(`${name} is not in a row`);
  return row;
}

// 12.9: a row reads what Proxmox's OSD tree shows, and an OSD running an older
// version than the newest listed is marked (ceph/OSD.js render_version).
describe("OSDTable", () => {
  it("reads an OSD's class and usage", () => {
    grantPermissions("view:ceph");
    renderWithProviders(
      <OSDTable
        clusterId="c1"
        osds={[osd(0, { device_class: "hdd", percent_used: 12.34 })]}
      />,
    );
    expect(within(rowOf("osd.0")).getByText("hdd")).toBeInTheDocument();
    expect(within(rowOf("osd.0")).getByText("12.34%")).toBeInTheDocument();
  });

  it("marks an OSD behind the newest version listed", () => {
    grantPermissions("view:ceph");
    const restart =
      "A newer version is installed on this host: restart the OSD to run it.";
    renderWithProviders(
      <OSDTable
        clusterId="c1"
        osds={[
          osd(0, { ceph_version_short: "19.2.3", host_version: "19.2.3" }),
          osd(1, { ceph_version_short: "19.2.2", host_version: "19.2.3" }),
        ]}
      />,
    );
    expect(within(rowOf("osd.1")).getByText(restart)).toBeInTheDocument();
    expect(within(rowOf("osd.0")).queryByText(restart)).toBeNull();
  });

  // Details reads the OSD's metadata, then one device's volume on request;
  // Encrypted shows only when Proxmox says; a deep scrub confirms, then posts deep.
  it("reads an OSD's details and scrubs it", async () => {
    grantPermissions("view:ceph", "manage:ceph");
    vi.resetAllMocks();
    vi.mocked(apiClient.get).mockImplementation((path: string) =>
      Promise.resolve(
        path.endsWith("/metadata")
          ? {
              osd: {
                hostname: "pve-01",
                id: 0,
                mem_usage: 0,
                osd_data: "/var/lib/ceph/osd/ceph-0",
                osd_objectstore: "bluestore",
                version: "19.2.3 (squid)",
                front_addr: "[v2:192.0.2.1:6800/1234,v1:192.0.2.1:6801/1234]",
                back_addr: "[v2:192.0.2.2:6802/1234,v1:192.0.2.2:6803/1234]",
                hb_front_addr: "",
                hb_back_addr: "",
              },
              devices: [
                {
                  device: "block",
                  dev_node: "/dev/dm-1",
                  physical_device: "sda",
                  size: 1000,
                  support_discard: true,
                  type: "ssd",
                },
              ],
            }
          : { lv_name: "osd-block-x", lv_size: 1000 },
      ),
    );
    vi.mocked(apiClient.post).mockResolvedValue({ status: "applied" });
    const user = setupUser();
    renderWithProviders(<OSDTable clusterId="c1" osds={[osd(0, {})]} />);

    await user.click(screen.getByRole("button", { name: "Devices of osd.0" }));
    await user.click(screen.getByRole("button", { name: "Details" }));
    expect(await screen.findByText("bluestore")).toBeInTheDocument();
    expect(screen.queryByText("Encrypted")).toBeNull();
    expect(screen.getByText("v2: 192.0.2.1:6800")).toBeInTheDocument();
    expect(screen.getByText("v1: 192.0.2.1:6801")).toBeInTheDocument();
    expect(screen.queryByText(/1234|\[/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "Volume details" }));
    expect(await screen.findByText("osd-block-x")).toBeInTheDocument();
    expect(apiClient.get).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/ceph/osds/0/lv-info?type=block",
    );
    await user.keyboard("{Escape}");

    await user.click(screen.getByRole("button", { name: "Actions for osd.0" }));
    await user.click(
      await screen.findByRole("menuitem", { name: "Deep scrub" }),
    );
    expect(apiClient.post).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Deep scrub" }));
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/ceph/osds/0/scrub",
      { deep: true },
    );
  });
});
