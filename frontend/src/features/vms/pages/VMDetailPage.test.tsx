import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { renderWithProviders } from "@/test/test-utils";
import { useAuthStore } from "@/stores/auth-store";
import { GUEST_ACTION_PERMISSIONS, grantPermissions } from "@/test/permissions";
import { formatExactDateTime } from "@/lib/format";
import { VMDetailPage } from "./VMDetailPage";
import { ApiClientError } from "@/lib/api-client";
import type { VMResponse } from "@/types/api";
import type { GuestAgentResponse } from "../api/vm-queries";

const mockVM: VMResponse = {
  id: "vm-uuid-1",
  cluster_id: "cluster-1",
  node_id: "node-1",
  vmid: 100,
  name: "test-vm-1",
  type: "qemu",
  status: "running",
  cpu_count: 4,
  mem_total: 8589934592,
  disk_total: 107374182400,
  uptime: 86400,
  template: false,
  tags: "web,prod",
  ha_state: "",
  pool: "",
  ostype: "",
  config_ostype: "",
  last_seen_at: "2024-01-01T00:00:00Z",
  created_at: "2024-01-01T00:00:00Z",
  updated_at: "2024-01-01T00:00:00Z",
};

let mockVMError: Error | null = null;
// What useVM serves for the current test; renderPage sets it.
let mockCurrentVM: VMResponse = mockVM;
// What useGuestAgentInfo serves for the current test.
let mockAgent: GuestAgentResponse = { running: false };
// Whether the guest's portal read says it is handed over.
let mockHandedOver = false;

vi.mock(
  "@/features/portal-admin/api/portal-admin-queries",
  async (importOriginal) => ({
    ...(await importOriginal<
      typeof import("@/features/portal-admin/api/portal-admin-queries")
    >()),
    useGuestPortal: (_c: string, _v: number, enabled = true) => ({
      data: enabled ? { handed_over: mockHandedOver } : undefined,
    }),
  }),
);

vi.mock("@/features/tasks/api/tasks-queries", async (importOriginal) => ({
  ...(await importOriginal<
    typeof import("@/features/tasks/api/tasks-queries")
  >()),
  useTaskStatus: () => ({ data: null }),
  useTaskLog: () => ({ data: null, isLoading: false }),
}));

vi.mock("../api/vm-queries", () => ({
  useBlockJobs: () => ({
    data: {
      running: true,
      jobs: [
        {
          device: "drive-scsi0",
          type: "mirror",
          completed: 1,
          total: 4,
          speed_limit: 0,
        },
      ],
      unparsed: [],
    },
    error: null,
    dataUpdatedAt: 0,
  }),
  useVM: () => ({
    data: mockCurrentVM,
    isLoading: false,
    error: mockVMError,
  }),
  useVMAction: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useCloneVM: () => ({
    mutate: vi.fn(),
    isPending: false,
    reset: vi.fn(),
  }),
  useDestroyVM: () => ({
    mutate: vi.fn(),
    isPending: false,
    reset: vi.fn(),
  }),
  useMigrateContainer: () => ({
    mutate: vi.fn(),
    isPending: false,
    reset: vi.fn(),
  }),
  useClusterVMIDs: () => ({
    data: new Set<number>(),
  }),
  useGuestFeature: () => ({ data: undefined }),
  useSuggestedVMID: () => undefined,
  useSetResourceConfig: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useSetVMConfig: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useVMConfig: () => ({
    data: null,
    isLoading: false,
  }),
  useContainerConfig: () => ({
    data: null,
    isLoading: false,
  }),
  useSnapshots: () => ({
    data: [],
    isLoading: false,
  }),
  useSnapshotCapability: () => ({
    data: { supported: true, blocking_volumes: [] },
    isLoading: false,
  }),
  useCreateSnapshot: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useDeleteSnapshot: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useRollbackSnapshot: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useResizeDisk: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useCreateVM: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useCreateContainer: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useResourcePools: () => ({
    data: [],
    isLoading: false,
  }),
  useSetVMPool: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useMoveDisk: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useTaskHistory: () => ({
    data: [],
    isLoading: false,
  }),
  useClearTaskHistory: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useAttachDisk: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useDetachDisk: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useScheduledTasks: () => ({
    data: [],
    isLoading: false,
  }),
  useCreateSchedule: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useDeleteSchedule: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useGuestAgentInfo: () => ({
    data: mockAgent,
    isLoading: false,
  }),
  useConvertToTemplate: () => ({
    mutate: vi.fn(),
    isPending: false,
    isError: false,
    reset: vi.fn(),
  }),
  useCloneToTemplate: () => ({
    mutate: vi.fn(),
    isPending: false,
    isError: false,
    reset: vi.fn(),
  }),
}));

// A running container's interfaces as GET …/interfaces answers them, lo first.
vi.mock("../api/container-interfaces-queries", () => ({
  useContainerInterfaces: () => ({
    data: [
      {
        name: "lo",
        "hardware-address": "00:00:00:00:00:00",
        "ip-addresses": [
          { "ip-address": "127.0.0.1", "ip-address-type": "ipv4", prefix: 8 },
        ],
      },
      {
        name: "eth0",
        "hardware-address": "02:00:00:00:00:01",
        "ip-addresses": [
          { "ip-address": "192.0.2.10", "ip-address-type": "ipv4", prefix: 24 },
        ],
      },
    ],
    isPending: false,
    isError: false,
    error: null,
  }),
}));

vi.mock("@/features/clusters/api/cluster-queries", () => ({
  useCluster: () => ({
    data: { name: "cluster01" },
  }),
  useClusterNodes: () => ({
    data: [],
  }),
  useClusterStorage: () => ({
    data: [],
  }),
  useClusterVMs: () => ({
    data: [],
  }),
  useNodeBridges: () => ({
    data: [],
  }),
  useMachineTypes: () => ({
    data: [],
  }),
  useCPUModels: () => ({
    data: [],
  }),
}));

vi.mock("@/features/storage/api/storage-queries", () => ({
  useClusterStorage: () => ({
    data: [],
  }),
  useNodeStorageFormats: () => ({ data: undefined }),
}));

function pageRoutes() {
  return (
    <Routes>
      <Route
        path="/inventory/:kind/:clusterId/:vmId"
        element={<VMDetailPage />}
      />
      <Route path="/inventory" element={<p>Inventory page</p>} />
    </Routes>
  );
}

function renderPage(kind: string = "vm", vm: Partial<VMResponse> = {}) {
  mockCurrentVM = { ...mockVM, ...vm };

  return renderWithProviders(pageRoutes(), {
    router: { initialEntries: [`/inventory/${kind}/cluster-1/vm-uuid-1`] },
  });
}

describe("VMDetailPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockCurrentVM = mockVM;
    mockVMError = null;
    mockAgent = { running: false };
    mockHandedOver = false;
    grantPermissions(...GUEST_ACTION_PERMISSIONS);
  });

  // get-osinfo's name is the OS, which the Guest agent card showed as the
  // Hostname; the hostname is the route's own field.
  it("shows the guest agent's hostname, not the OS name, as Hostname", () => {
    mockAgent = {
      running: true,
      os_info: {
        name: "Ubuntu",
        "kernel-version": "#1 SMP",
        "kernel-release": "6.8.0-1-generic",
        machine: "x86_64",
        id: "ubuntu",
        "pretty-name": "Ubuntu 24.04 LTS",
        version: "24.04 LTS",
        "version-id": "24.04",
      },
      hostname: "linux01",
    };
    renderPage();
    expect(screen.getByText("Hostname").nextElementSibling).toHaveTextContent(
      /^linux01$/,
    );
  });

  // Proxmox shows a running container's addresses on its Summary; the
  // Overview showed none, so a DHCP container's address was nowhere there.
  it("lists a running container's interfaces on its Overview, without lo", () => {
    renderPage("ct", { type: "lxc" });
    expect(
      screen.getByRole("table", { name: "Network interfaces" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "eth0" })).toBeInTheDocument();
    expect(screen.getByText("192.0.2.10/24")).toBeInTheDocument();
    expect(screen.queryByRole("cell", { name: "lo" })).toBeNull();
  });

  // The collector can drop a destroyed guest's row before the destroy dialog
  // hears its task finish; the page then unmounted the dialog and stayed on
  // "Resource not found" instead of going back to the inventory.
  it("goes back to the inventory when the guest it is destroying disappears", async () => {
    const view = renderPage("vm", { status: "stopped" });
    await userEvent.click(
      screen.getAllByRole("button", { name: "More actions" })[0] as HTMLElement,
    );
    await userEvent.click(screen.getByRole("menuitem", { name: "Destroy" }));
    mockCurrentVM = undefined as unknown as VMResponse;
    view.rerender(pageRoutes());
    expect(await screen.findByText("Inventory page")).toBeTruthy();
  });

  it.each([
    // Over HTTP/2 an answer without a body has no status text either.
    [new ApiClientError(429, { error: "unknown", message: "" }), "HTTP 429"],
    [
      new TypeError("Failed to fetch"),
      "The request failed — check your connection and try again.",
    ],
  ])("says what failed when the answer does not (%s)", (error, text) => {
    mockVMError = error;
    renderPage();
    expect(screen.getByText(text)).toBeInTheDocument();
  });

  it("names the guest, its state and where it sits", () => {
    renderPage();
    expect(
      screen.getByRole("heading", { level: 1, name: "test-vm-1" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Running")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "cluster01" })).toHaveAttribute(
      "href",
      "/clusters/cluster-1",
    );
  });

  // Proxmox VE 9.3's guest identity, with when the guest was registered in this
  // cluster on hover; nothing for a guest without one.
  it.each([
    { uid: "abcdefghij234567klmn", rtime: 1764200000000, shown: true },
    { uid: "", rtime: 0, shown: false },
  ])("shows the guest's Unique ID ($uid): $shown", ({ uid, rtime, shown }) => {
    renderPage("vm", { uid, rtime });
    expect(screen.queryByText("Unique ID") !== null).toBe(shown);
    expect(screen.queryByText("abcdefghij234567klmn")?.title).toBe(
      shown
        ? `Registered in this cluster ${formatExactDateTime(rtime)}`
        : undefined,
    );
  });

  // The strip is the chart's selector: one measure is drawn large at a time.
  it("draws the measure picked in the performance strip", async () => {
    renderPage();
    expect(screen.getByText("CPU usage")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: /^Network/ }));
    expect(screen.queryByText("CPU usage")).toBeNull();
    expect(screen.getByText("Network in")).toBeInTheDocument();
    expect(screen.getByText("Network out")).toBeInTheDocument();
  });

  it("renders overview tab with resource info", () => {
    renderPage();
    expect(screen.getByText("100")).toBeInTheDocument(); // VMID
    expect(screen.getByText("4")).toBeInTheDocument(); // CPUs
    expect(screen.getByText("QEMU")).toBeInTheDocument();
  });

  it("renders tabs for Overview and Snapshots", () => {
    renderPage();
    expect(screen.getByRole("tab", { name: /overview/i })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /snapshots/i })).toBeInTheDocument();
  });

  it("shows action buttons for running VM", () => {
    renderPage();
    expect(
      screen.getByRole("button", { name: /shutdown/i }),
    ).toBeInTheDocument();
    // Clone and the other rare actions sit behind this (VMActions.test).
    expect(
      screen.getByRole("button", { name: "More actions" }),
    ).toBeInTheDocument();
  });

  // The header's pencils answered 403 for a role without what their routes
  // take: the pool route manage:pool, a rename the config route's manage:vm.
  it.each([
    ["Change pool", ["manage:pool"], true],
    ["Change pool", [], false],
    ["Rename", ["manage:vm"], true],
    ["Rename", [], false],
  ])("offers %s with %j: %s", (title, granted, offered) => {
    grantPermissions("view:vm", ...granted);
    renderPage();
    expect(screen.queryByTitle(title) !== null).toBe(offered);
  });

  // History reads the audit log and opens Proxmox task logs; with either
  // grant missing it would be a tab of refusals, so it is not offered.
  it.each([
    [["view:audit", "view:task"], true],
    [["view:audit"], false],
    [["view:task"], false],
  ])("offers the History tab with %o: %s", (permissions, shown) => {
    useAuthStore.setState({
      user: {
        id: "u1",
        email: "u@example.test",
        display_name: "U",
        role: "user",
      },
      permissions,
    });
    renderPage();
    expect(screen.queryByRole("tab", { name: /history/i }) !== null).toBe(
      shown,
    );
    useAuthStore.setState({ user: null, permissions: [] });
  });

  // Handing a guest over takes manage:portal on its cluster. A template cannot be handed over: its tab
  // shows only while a handover is still on it, for staff to detach.
  it.each([
    [["manage:portal"], false, false, true],
    [["view:vm"], false, false, false],
    [["manage:portal"], true, false, false],
    [["manage:portal"], true, true, true],
  ])(
    "offers the Portal tab with %o, template=%s, handed over=%s: %s",
    (permissions, template, handedOver, shown) => {
      grantPermissions(...permissions);
      mockHandedOver = handedOver;
      renderPage("vm", { template, status: "stopped" });
      expect(screen.queryByRole("tab", { name: "Portal" }) !== null).toBe(
        shown,
      );
    },
  );

  // The block-job route asks only view:vm; without the History tab, where
  // the live jobs sit, they show on the Overview, and never twice.
  it.each([
    [["view:vm"], 1],
    [["view:vm", "view:audit", "view:task"], 0],
  ])(
    "with %o shows %i block-job card on a running VM's Overview",
    (permissions, cards) => {
      useAuthStore.setState({
        user: {
          id: "u1",
          email: "u@example.test",
          display_name: "U",
          role: "user",
        },
        permissions,
      });
      renderPage();
      expect(screen.queryAllByTestId("block-job")).toHaveLength(cards);
      useAuthStore.setState({ user: null, permissions: [] });
    },
  );

  // Guest tools are a Windows-only concept, and this page is the one place the
  // guest's OS is classified — VMGuestToolsCard trusts the gate rather than
  // re-deriving it. Drop the gate and every Linux VM's page fires a
  // cluster-wide guest-tools request, and 403s it without view:guest_tools.
  it("hides the Guest tools tab for a non-Windows guest", () => {
    renderPage();
    expect(
      screen.queryByRole("tab", { name: /guest tools/i }),
    ).not.toBeInTheDocument();
  });

  // Both limbs of the OR, because either alone is enough to make a guest
  // Windows: config_ostype is the authoritative Proxmox setting, and the
  // agent-reported ostype covers guests whose config never named an OS.
  // Stopped so the Overview guest-agent panel — the one other guest-tools
  // reader — stays unmounted and no query fires.
  it.each([{ config_ostype: "win11" }, { ostype: "mswindows" }])(
    "shows the Guest tools tab for a Windows guest (%o)",
    (os) => {
      renderPage("vm", { ...os, status: "stopped" });
      expect(
        screen.getByRole("tab", { name: /guest tools/i }),
      ).toBeInTheDocument();
    },
  );

  // ?tab=monitor on a template must land on the Overview, not an empty panel.
  it.each([
    [false, "Monitor command"],
    [true, null],
  ])("a ?tab=monitor deep link, template=%s", (template, input) => {
    grantPermissions(...GUEST_ACTION_PERMISSIONS, "console:vm");
    mockCurrentVM = { ...mockVM, template, status: "stopped" };
    renderWithProviders(pageRoutes(), {
      router: {
        initialEntries: ["/inventory/vm/cluster-1/vm-uuid-1?tab=monitor"],
      },
    });
    const box = screen.queryByLabelText("Monitor command");
    if (input) expect(box).toBeInTheDocument();
    else {
      expect(box).not.toBeInTheDocument();
      expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute(
        "aria-selected",
        "true",
      );
    }
  });
});
