import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { useAuthStore } from "@/stores/auth-store";
import { VeeamClusterMapping } from "./VeeamClusterMapping";
import type { VeeamCluster, VeeamInfrastructureGuest } from "../types/backup";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const mockedList = vi.mocked(apiClient.list);
const mockedPut = vi.mocked(apiClient.put);

const C02 = "c0000000-0000-4000-8000-000000000001";

function veeamCluster(over: Partial<VeeamCluster> = {}): VeeamCluster {
  return {
    id: "vc-1",
    veeam_ref: "a7e1c3d5-2b4f-4a6c-8e0d-1f3b5d7e9a1c",
    is_placeholder: false,
    name: "cluster01",
    cluster_id: null,
    cluster_name: "",
    suggested_cluster_id: null,
    suggested_cluster_name: "",
    suggestion_matches: 0,
    inventory_guests: 18,
    not_managed: false,
    object_count: 18,
    last_seen_at: "2026-08-27T02:00:00Z",
    ...over,
  };
}

function guest(
  over: Partial<VeeamInfrastructureGuest> = {},
): VeeamInfrastructureGuest {
  return {
    id: "infra-1",
    veeam_ref: "33de6836-c00c-4d7c-bd37-2bdf37743b47",
    role: "worker",
    name: "vbr01-worker01",
    host_name: "pve-01.example.com",
    is_disabled: false,
    is_online: false,
    cluster_id: C02,
    cluster_name: "cluster02",
    vmid: 103,
    guest_name: "vbr01-worker01",
    last_seen_at: "2026-08-27T02:00:00Z",
    ...over,
  };
}

describe("VeeamClusterMapping", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockedList.mockResolvedValue([{ id: C02, name: "cluster02" }]);
  });

  // Mapping is an install-wide manage:veeam check: anyone else is shown the
  // mapping, read-only.
  it.each<[string, string[], string[], boolean]>([
    ["view:veeam", ["view:veeam"], ["view:veeam"], false],
    ["manage:veeam on a cluster", ["manage:veeam"], [], false],
    ["manage:veeam install-wide", ["manage:veeam"], ["manage:veeam"], true],
  ])(
    "offers the mapping as a choice by grant: %s",
    (_, permissions, globalPermissions, offered) => {
      useAuthStore.setState({ user: null, permissions, globalPermissions });
      renderWithProviders(
        <VeeamClusterMapping
          serverId="srv-1"
          veeamClusters={[veeamCluster()]}
          infrastructure={[]}
        />,
      );
      const select = screen.getByRole("combobox", {
        name: "Nexara cluster for cluster01",
      });
      expect(select.hasAttribute("disabled")).toBe(!offered);
    },
  );

  it("warns that an unmapped cluster is invisible, not merely untidy", () => {
    renderWithProviders(
      <VeeamClusterMapping
        serverId="srv-1"
        veeamClusters={[veeamCluster()]}
        infrastructure={[]}
      />,
    );
    // The consequence, not the state. An operator has no other way to learn
    // that these guests are missing from coverage entirely.
    expect(
      screen.getByText(/missing from backup coverage/i),
    ).toBeInTheDocument();
  });

  it("says nothing when every cluster is mapped", () => {
    renderWithProviders(
      <VeeamClusterMapping
        serverId="srv-1"
        veeamClusters={[
          veeamCluster({ cluster_id: C02, cluster_name: "cluster02" }),
        ]}
        infrastructure={[]}
      />,
    );
    expect(
      screen.queryByText(/missing from backup coverage/i),
    ).not.toBeInTheDocument();
    expect(screen.getByText("Mapped")).toBeInTheDocument();
  });

  it("does not ask to map an empty earlier mapping that was never set", () => {
    // Kept on purpose: it is what stops new clusters being mapped
    // automatically, and mapping it to clear a warning would undo that.
    renderWithProviders(
      <VeeamClusterMapping
        serverId="srv-1"
        veeamClusters={[
          veeamCluster({ is_placeholder: true, name: "", object_count: 0 }),
        ]}
        infrastructure={[]}
      />,
    );
    expect(
      screen.queryByText(/missing from backup coverage/i),
    ).not.toBeInTheDocument();
    expect(screen.getByText(/Kept so new clusters/)).toBeInTheDocument();
  });

  it("names the mapped cluster even when it is absent from the caller's cluster list", async () => {
    // Changing a mapping needs only GLOBAL manage:veeam, while /clusters is
    // filtered by per-cluster view:cluster — so a legitimate operator can be
    // mapped to a cluster they cannot list. Falling back to the "Not mapped"
    // placeholder beside a "Mapped" badge would be the one claim this control
    // must never get wrong.
    mockedList.mockResolvedValue([]);
    renderWithProviders(
      <VeeamClusterMapping
        serverId="srv-1"
        veeamClusters={[
          veeamCluster({ cluster_id: C02, cluster_name: "cluster02" }),
        ]}
        infrastructure={[]}
      />,
    );
    expect(await screen.findByText("cluster02")).toBeInTheDocument();
  });

  it("lists the guests coverage excludes, so the exclusion can be inspected", () => {
    renderWithProviders(
      <VeeamClusterMapping
        serverId="srv-1"
        veeamClusters={[
          veeamCluster({ cluster_id: C02, cluster_name: "cluster02" }),
        ]}
        infrastructure={[guest()]}
      />,
    );
    // An exclusion nobody can see is indistinguishable from a coverage bug.
    // Twice by design: the name Veeam knows it by, and the guest it matched.
    expect(screen.getAllByText(/vbr01-worker01/)).toHaveLength(2);
    expect(screen.getByText("Worker")).toBeInTheDocument();
    expect(screen.getByText("(cluster02 #103)")).toBeInTheDocument();
  });

  it("flags a Veeam-owned machine that matched no guest", () => {
    renderWithProviders(
      <VeeamClusterMapping
        serverId="srv-1"
        veeamClusters={[
          veeamCluster({ cluster_id: C02, cluster_name: "cluster02" }),
        ]}
        infrastructure={[
          guest({ vmid: null, cluster_id: null, cluster_name: "" }),
        ]}
      />,
    );
    // It is still being counted as an ordinary unprotected VM, which is the
    // noise this whole eligibility model exists to remove.
    expect(
      screen.getByText(/no guest on a mapped cluster/i),
    ).toBeInTheDocument();
  });

  it("applies the suggested cluster in one click, through the mapping route", async () => {
    useAuthStore.setState({
      user: null,
      permissions: ["manage:veeam"],
      globalPermissions: ["manage:veeam"],
    });
    mockedPut.mockResolvedValue(veeamCluster({ cluster_id: C02 }));
    renderWithProviders(
      <VeeamClusterMapping
        serverId="srv-1"
        veeamClusters={[
          veeamCluster({
            suggested_cluster_id: C02,
            suggested_cluster_name: "cluster02",
            suggestion_matches: 4,
            inventory_guests: 4,
          }),
        ]}
        infrastructure={[]}
      />,
    );
    expect(
      screen.getByText("Suggested: cluster02, 4 of 4 guests match"),
    ).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Use" }));
    expect(mockedPut).toHaveBeenCalledWith(
      "/api/v1/veeam-servers/srv-1/clusters/vc-1",
      { cluster_id: C02, not_managed: false },
    );
  });

  it("marks a cluster this Nexara does not manage, through the mapping route", async () => {
    useAuthStore.setState({
      user: null,
      permissions: ["manage:veeam"],
      globalPermissions: ["manage:veeam"],
    });
    mockedPut.mockResolvedValue(veeamCluster({ not_managed: true }));
    const user = setupUser();
    renderWithProviders(
      <VeeamClusterMapping
        serverId="srv-1"
        veeamClusters={[veeamCluster()]}
        infrastructure={[]}
      />,
    );
    expect(screen.getByText(/Choose Not managed here/)).toBeInTheDocument();
    await user.click(
      screen.getByRole("combobox", { name: "Nexara cluster for cluster01" }),
    );
    await user.click(
      await screen.findByRole("option", { name: "Not managed here" }),
    );
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalledWith(
        "/api/v1/veeam-servers/srv-1/clusters/vc-1",
        { cluster_id: null, not_managed: true },
      );
    });
  });

  it("asks nothing of a cluster marked not managed here", () => {
    renderWithProviders(
      <VeeamClusterMapping
        serverId="srv-1"
        veeamClusters={[veeamCluster({ not_managed: true })]}
        infrastructure={[]}
      />,
    );
    expect(
      screen.queryByText(/missing from backup coverage/i),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole("combobox", { name: "Nexara cluster for cluster01" }),
    ).toHaveTextContent("Not managed here");
  });

  it("says when a mapped cluster's guests match a different one", () => {
    renderWithProviders(
      <VeeamClusterMapping
        serverId="srv-1"
        veeamClusters={[
          veeamCluster({
            cluster_id: "c0000000-0000-4000-8000-000000000009",
            cluster_name: "cluster09",
            suggested_cluster_id: C02,
            suggested_cluster_name: "cluster02",
            suggestion_matches: 4,
            inventory_guests: 4,
          }),
        ]}
        infrastructure={[]}
      />,
    );
    expect(
      screen.getByText(
        /Its guests match cluster02 \(4 of 4 guests match\), not cluster09/,
      ),
    ).toBeInTheDocument();
  });
});
