import { beforeEach, describe, it, expect, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { createAppQueryClient } from "@/test/app-query-client";
import { apiClient } from "@/lib/api-client";
import { EditHARuleForm, HARuleForm } from "./HARuleForm";
import type { HARuleEntry } from "../api/ha-queries";
import type { VMResponse, NodeResponse } from "@/types/api";

// The real hooks over a mocked transport, so a save's body is what the form
// hands to the API.
vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
const mockedList = vi.mocked(apiClient.list);
const mockedPost = vi.mocked(apiClient.post);
const mockedPut = vi.mocked(apiClient.put);

beforeEach(() => {
  vi.clearAllMocks();
  // vm:100 is HA-managed already, so a save writes the rule alone.
  mockedList.mockImplementation((path: string) =>
    Promise.resolve(path.endsWith("/ha/resources") ? [{ sid: "vm:100" }] : []),
  );
  mockedPost.mockResolvedValue(undefined);
  mockedPut.mockResolvedValue(undefined);
});

function makeVM(
  vmid: number,
  name: string,
  type: "qemu" | "lxc" = "qemu",
): VMResponse {
  return {
    id: `vm-${String(vmid)}`,
    cluster_id: "c1",
    node_id: "n1",
    vmid,
    name,
    type,
    status: "running",
    template: false,
    cpus: 1,
    cpu_usage: 0,
    mem_used: 0,
    mem_total: 0,
    disk_used: 0,
    disk_total: 0,
    uptime: 0,
    tags: "",
    created_at: "",
    updated_at: "",
  } as unknown as VMResponse;
}

function makeNode(name: string): NodeResponse {
  return {
    id: `node-${name}`,
    cluster_id: "c1",
    name,
    status: "online",
    cpu_count: 4,
    cpu_usage: 0,
    mem_used: 0,
    mem_total: 0,
    disk_total: 0,
    uptime: 0,
    pve_version: "",
    ssl_fingerprint: "",
    created_at: "",
    updated_at: "",
  } as unknown as NodeResponse;
}

describe("HARuleForm", () => {
  const vms = [makeVM(100, "web-1"), makeVM(101, "db-1")];
  const nodes = [makeNode("pve1"), makeNode("pve2")];

  it("renders node-affinity fields by default in create mode", () => {
    renderWithProviders(
      <HARuleForm
        mode="create"
        clusterId="c1"
        pveVersion="9.0.6"
        allVMs={vms}
        allNodes={nodes}
        onSuccess={() => undefined}
      />,
    );

    // Node-affinity-specific
    expect(screen.getByText(/Nodes and priorities/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Strict/i)).toBeInTheDocument();
    // Resource-affinity-specific should NOT be present
    expect(
      screen.queryByText(/Positive \(keep together\)/i),
    ).not.toBeInTheDocument();
  });

  it("switches to resource-affinity fields when type changes", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <HARuleForm
        mode="create"
        clusterId="c1"
        pveVersion="9.0.6"
        allVMs={vms}
        allNodes={nodes}
        onSuccess={() => undefined}
      />,
    );

    // The Type Select is the only combobox in initial create-mode render.
    const [typeTrigger] = screen.getAllByRole("combobox");
    if (!typeTrigger) throw new Error("Type select not rendered");
    await user.click(typeTrigger);
    await user.click(
      screen.getByRole("option", { name: /Resource affinity/i }),
    );

    // Now resource-affinity-specific should appear and node-affinity should disappear
    expect(
      screen.getAllByText(/Positive \(keep together\)/i).length,
    ).toBeGreaterThan(0);
    expect(screen.queryByText(/Nodes and priorities/i)).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/Strict/i)).not.toBeInTheDocument();
  });

  it("flags an invalid rule name (with spaces) before submit and disables Create", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <HARuleForm
        mode="create"
        clusterId="c1"
        pveVersion="9.0.6"
        allVMs={vms}
        allNodes={nodes}
        onSuccess={() => undefined}
      />,
    );

    const nameInput = screen.getByPlaceholderText("my-rule");
    await user.type(nameInput, "test rule");

    expect(screen.getByText(/no spaces/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Create$/i })).toBeDisabled();

    // A valid name clears the error.
    await user.clear(nameInput);
    await user.type(nameInput, "test-rule");
    expect(screen.queryByText(/no spaces/i)).not.toBeInTheDocument();
  });

  it("filters the resource list via the search box", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <HARuleForm
        mode="create"
        clusterId="c1"
        pveVersion="9.0.6"
        allVMs={vms}
        allNodes={nodes}
        onSuccess={() => undefined}
      />,
    );

    // Both VMs are visible initially.
    expect(screen.getByText("web-1")).toBeInTheDocument();
    expect(screen.getByText("db-1")).toBeInTheDocument();

    await user.type(
      screen.getByPlaceholderText(/Search by name or ID/i),
      "web",
    );

    expect(screen.getByText("web-1")).toBeInTheDocument();
    expect(screen.queryByText("db-1")).not.toBeInTheDocument();
  });

  it("locks rule name and type in edit mode", () => {
    renderWithProviders(
      <HARuleForm
        mode="edit"
        clusterId="c1"
        pveVersion="9.0.6"
        allVMs={vms}
        allNodes={nodes}
        rule={{
          rule: "my-rule",
          type: "node-affinity",
          resources: "vm:100",
          nodes: "pve1:50",
          strict: 1,
          disable: 0,
        }}
        onSuccess={() => undefined}
      />,
    );

    const nameInput = screen.getByDisplayValue("my-rule");
    expect(nameInput).toBeDisabled();
    expect(screen.getByRole("switch", { name: "Enable" })).toBeChecked();
  });
});

const RULES = "/api/v1/clusters/c1/ha/rules";

describe("HARuleForm — what a save sends", () => {
  const vms = [makeVM(100, "linux01"), makeVM(101, "linux02")];
  const nodes = [makeNode("pve-01"), makeNode("pve-02")];

  // Proxmox's Enable is on for a new rule, and off sends disable=1. Avoid
  // Nodes (negative) inverts the checked nodes and sends them bare.
  it.each([
    {
      what: "Enable off",
      act: "enable",
      want: { disable: 1, nodes: "pve-01" },
    },
    {
      what: "Avoid Nodes",
      act: "avoid",
      want: { affinity: "negative", nodes: "pve-02" },
    },
  ])("creates with $what as $want", async ({ act, want }) => {
    const user = userEvent.setup();
    renderWithProviders(
      <HARuleForm
        mode="create"
        clusterId="c1"
        pveVersion="9.2.6"
        allVMs={vms}
        allNodes={nodes}
        onSuccess={() => undefined}
      />,
    );
    await user.type(screen.getByPlaceholderText("my-rule"), "rule01");
    const guest = screen.getByText("linux01").closest("label");
    if (!(guest instanceof HTMLElement)) throw new Error("no guest row");
    await user.click(within(guest).getByRole("checkbox"));
    const node = screen.getByText("pve-01").closest("tr");
    if (!(node instanceof HTMLElement)) throw new Error("no node row");
    await user.click(within(node).getByRole("checkbox"));
    if (act === "enable") {
      await user.click(screen.getByRole("switch", { name: "Enable" }));
    } else {
      await user.click(screen.getByRole("combobox", { name: "Affinity" }));
      await user.click(
        screen.getByRole("option", { name: "Avoid Nodes (negative)" }),
      );
    }
    await user.click(screen.getByRole("button", { name: "Create" }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost.mock.calls[0]).toEqual([
      RULES,
      expect.objectContaining({ rule: "rule01", resources: "vm:100", ...want }),
    ]);
  });

  // The editor reads the rules again as it opens: on the app's own cache
  // times the listed digest (a) is the stale one, and the save sends the
  // fresh read's (b).
  it("edits from a fresh read, and sends its digest", async () => {
    const rule: HARuleEntry = {
      rule: "rule01",
      type: "resource-affinity",
      resources: "vm:100,vm:101",
      affinity: "negative",
      digest: "a",
    };
    const client = createAppQueryClient();
    client.setQueryData(["clusters", "c1", "ha", "rules"], [rule]);
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(path === RULES ? [{ ...rule, digest: "b" }] : []),
    );
    const user = userEvent.setup();
    renderWithProviders(
      <EditHARuleForm
        clusterId="c1"
        pveVersion="9.2.6"
        ruleId="rule01"
        allVMs={vms}
        allNodes={nodes}
        onSuccess={() => undefined}
      />,
      { client },
    );
    await user.click(await screen.findByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalledTimes(1);
    });
    expect(mockedPut.mock.calls[0]?.[1]).toMatchObject({ digest: "b" });
  });
});
