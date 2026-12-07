import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { ClusterInformation } from "./ClusterInformation";

const BASE = "/api/v1/clusters/c1/config";
const TOTEM = { cluster_name: "cluster01", config_version: "3" };

afterEach(() => {
  vi.unstubAllGlobals();
});

// Proxmox answers {} for a QDevice that is not configured: no panel then, and
// one with its status when there is one.
it.each([
  ["none configured", {}, false],
  ["configured", { state: "Connected", qnetd_host: "192.0.2.40:5403" }, true],
])("QDevice panel, %s", async (_name, qdevice, shown) => {
  stubApi({ [`${BASE}/totem`]: TOTEM, [`${BASE}/qdevice`]: qdevice });
  renderWithProviders(<ClusterInformation clusterId="c1" nodeCount={3} />);
  await screen.findByText("cluster01");
  expect(screen.getByText("Number of nodes").nextSibling).toHaveTextContent(
    "3",
  );
  if (shown) {
    expect(await screen.findByText("192.0.2.40:5403")).toBeInTheDocument();
  } else {
    expect(screen.queryByText("QDevice")).not.toBeInTheDocument();
  }
});
