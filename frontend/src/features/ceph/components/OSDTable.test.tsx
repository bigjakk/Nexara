import { describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";

import { OSDTable } from "./OSDTable";
import type { CephOSD } from "../types/ceph";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";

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
});
