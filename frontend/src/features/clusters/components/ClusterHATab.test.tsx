import { describe, expect, it, vi, beforeEach } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ApiClientError } from "@/lib/api-client";

import { ClusterHATab } from "./ClusterHATab";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { createAppQueryClient } from "@/test/app-query-client";
import type {
  HAGroup,
  HAResource,
  HAStatusEntry,
} from "@/features/ha/api/ha-queries";

const CLUSTER = "cccccccc-0000-0000-0000-000000000003";

const listMock = vi.fn();
const getMock = vi.fn();
const putMock = vi.fn();
const postMock = vi.fn();
const deleteMock = vi.fn();

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock({
    list: (path: string) => listMock(path) as unknown,
    get: (path: string) => getMock(path) as unknown,
    put: (path: string, body: unknown) => putMock(path, body) as unknown,
    post: (path: string, body: unknown) => postMock(path, body) as unknown,
    delete: (path: string) => deleteMock(path) as unknown,
  }),
);

// Whether the signed-in user may manage HA: the state column is a select for
// a manager and a badge for everyone else.
let mockCanManage = true;
vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => mockCanManage }),
}));

// The guest's own execute permission, which the state select needs as well.
let mockCanExecute = true;
vi.mock("@/hooks/usePermissions", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@/hooks/usePermissions")>();
  return {
    usePermissions: () => ({
      ...actual.usePermissions(),
      canExecute: () => mockCanExecute,
    }),
  };
});

// A resource has a failback of its own only from PVE 9 (haResourceHasFailback).
const PVE9 = "9.0.6";
const PVE8 = "8.4.1";

// Resources as a PVE 9 cluster's raw config returns them: one on every
// default, where the three keys are ABSENT; one with explicit zeros, which
// Proxmox stores as written; one with explicit non-default values; and one
// that never set a state, which the API passes through as "".
const RESOURCES: HAResource[] = [
  { sid: "vm:101", type: "vm", state: "started", group: "", status: "" },
  {
    sid: "vm:102",
    type: "vm",
    state: "started",
    group: "",
    status: "",
    max_restart: 0,
    failback: 0,
  },
  {
    sid: "ct:103",
    type: "ct",
    state: "stopped",
    group: "",
    status: "",
    max_restart: 3,
    max_relocate: 2,
    failback: 1,
  },
  { sid: "vm:104", type: "vm", state: "", group: "", status: "" },
];

// The same guests on PVE 8, which has no resource failback to store.
const PVE8_RESOURCES: HAResource[] = [
  { sid: "vm:101", type: "vm", state: "started", group: "", status: "" },
  {
    sid: "vm:102",
    type: "vm",
    state: "started",
    group: "",
    status: "",
    max_restart: 0,
  },
];

// A guest not yet under HA, for the Add Resource dialog.
const UNMANAGED_VM = {
  id: "vm-row-105",
  cluster_id: CLUSTER,
  vmid: 105,
  name: "linux05",
  type: "qemu",
  template: false,
};

function serve(
  resources: HAResource[],
  groups: HAGroup[] = [],
  status: HAStatusEntry[] = [],
) {
  listMock.mockImplementation((path: string) => {
    if (path === `/api/v1/clusters/${CLUSTER}/ha/resources`) {
      return Promise.resolve(resources);
    }
    if (path === `/api/v1/clusters/${CLUSTER}/ha/status`) {
      return Promise.resolve(status);
    }
    if (path === `/api/v1/clusters/${CLUSTER}/ha/groups`) {
      return Promise.resolve(groups);
    }
    if (path === `/api/v1/clusters/${CLUSTER}/vms`) {
      return Promise.resolve([UNMANAGED_VM]);
    }
    return Promise.resolve([]);
  });
  // The resource editor's own read, GET .../ha/resources/:sid, answers the
  // resource the list holds, as Proxmox's read and index do.
  getMock.mockImplementation((path: string) => {
    const sid = /\/ha\/resources\/([^/]+)$/.exec(path)?.[1];
    return Promise.resolve(
      resources.find(
        (r) => sid !== undefined && r.sid === decodeURIComponent(sid),
      ) ?? {},
    );
  });
  putMock.mockResolvedValue(undefined);
  postMock.mockResolvedValue(undefined);
}

async function openResources(
  pveVersion: string,
  resources: HAResource[],
  groups: HAGroup[] = [],
  status: HAStatusEntry[] = [],
) {
  serve(resources, groups, status);
  const user = userEvent.setup();
  renderWithProviders(
    <ClusterHATab clusterId={CLUSTER} pveVersion={pveVersion} />,
    { client: createTestQueryClient({ keepCache: true }), router: false },
  );
  await user.click(screen.getByRole("button", { name: "Resources" }));
  await screen.findByText("vm:101");
  return user;
}

/** The Restart / Relocate and Failback cells of the row for sid. */
function settingsCells(sid: string) {
  const row = screen.getByText(sid).closest("tr");
  if (!(row instanceof HTMLElement)) throw new Error(`no row for ${sid}`);
  const cells = within(row).getAllByRole("cell");
  // Resource, State, Node, Request state, Group, Restart / Relocate, Failback, ...
  const counts = cells[5];
  const failback = cells[6];
  if (!counts || !failback) throw new Error(`row for ${sid} is too short`);
  return { counts, failback };
}

describe("ClusterHATab — HA resource settings", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockCanManage = true;
  });

  it("shows unset settings as Proxmox's defaults and set ones as themselves", async () => {
    await openResources(PVE9, RESOURCES);
    // The headers the cell indexes above rely on.
    expect(
      screen.getByRole("columnheader", { name: "Restart / relocate" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("columnheader", { name: "Failback" }),
    ).toBeInTheDocument();

    const defaulted = settingsCells("vm:101");
    expect(defaulted.counts).toHaveTextContent(
      /^1 \(default\) \/ 1 \(default\)$/,
    );
    expect(defaulted.failback).toHaveTextContent(/^On \(default\)$/);

    const zeros = settingsCells("vm:102");
    expect(zeros.counts).toHaveTextContent(/^0 \/ 1 \(default\)$/);
    expect(zeros.failback).toHaveTextContent(/^Off$/);

    const explicit = settingsCells("ct:103");
    expect(explicit.counts).toHaveTextContent(/^3 \/ 2$/);
    expect(explicit.failback).toHaveTextContent(/^On$/);
  });

  it("edits through the tab without writing back the settings it did not touch", async () => {
    const user = await openResources(PVE9, RESOURCES);
    await user.click(
      screen.getByRole("button", { name: "Edit resource vm:102" }),
    );

    const dialog = await screen.findByRole("dialog");
    // The dialog opens on the resource's real values: the explicit 0 as 0,
    // the unset max_relocate as the default, failback off.
    expect(await within(dialog).findByLabelText("Max restart")).toHaveValue(0);
    expect(within(dialog).getByLabelText("Max relocate")).toHaveValue(1);
    expect(
      within(dialog).getByRole("switch", { name: "Failback" }),
    ).not.toBeChecked();

    await user.type(within(dialog).getByLabelText("Comment"), "note");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(putMock.mock.calls[0]).toEqual([
      `/api/v1/clusters/${CLUSTER}/ha/resources/vm%3A102`,
      { comment: "note" },
    ]);
  });

  it("shows a resource with no stored state as started to a manager", async () => {
    await openResources(PVE9, RESOURCES);
    const row = screen.getByText("vm:104").closest("tr");
    if (!(row instanceof HTMLElement)) throw new Error("no row for vm:104");
    expect(within(row).getByRole("combobox")).toHaveTextContent("started");
  });

  it("shows a resource with no stored state as started to a viewer", async () => {
    mockCanManage = false;
    await openResources(PVE9, RESOURCES);
    const row = screen.getByText("vm:104").closest("tr");
    if (!(row instanceof HTMLElement)) throw new Error("no row for vm:104");
    // Resource, State, Node, Request state, ... — and no select for a viewer,
    // only the badge.
    expect(within(row).queryByRole("combobox")).not.toBeInTheDocument();
    expect(within(row).getAllByRole("cell")[3]).toHaveTextContent(/^started$/);
  });

  // The resources route is the raw config: the node and live state are
  // status/current's service rows, joined by sid, with the CRM's state beside
  // a verbose one that differs, and a dash for a resource with no row.
  it("shows each resource's node and live state from the HA status", async () => {
    await openResources(
      PVE9,
      RESOURCES,
      [],
      [
        {
          id: "service:vm:101",
          type: "service",
          sid: "vm:101",
          node: "pve-02",
          state: "migrate",
          crm_state: "migrate",
          status: "vm:101 (pve-02, migrate)",
        },
        {
          id: "service:vm:102",
          type: "service",
          sid: "vm:102",
          node: "pve-01",
          state: "starting",
          crm_state: "stopped",
          status: "vm:102 (pve-01, starting)",
        },
      ],
    );
    const cells = (sid: string) => {
      const row = screen.getByText(sid).closest("tr");
      if (!(row instanceof HTMLElement)) throw new Error(`no row for ${sid}`);
      return within(row).getAllByRole("cell");
    };
    await waitFor(() => {
      expect(cells("vm:101")[2]).toHaveTextContent(/^pve-02$/);
    });
    expect(cells("vm:101")[1]).toHaveTextContent(/^migrate$/);
    expect(cells("vm:102")[1]).toHaveTextContent(/^startingstopped$/);
    expect(cells("vm:104")[1]).toHaveTextContent(/^—$/);
    expect(cells("vm:104")[2]).toHaveTextContent(/^—$/);
    expect(
      screen.queryByRole("columnheader", { name: "Status" }),
    ).not.toBeInTheDocument();
  });

  it("has no failback column or switch on PVE 8, and an edit there never sends failback", async () => {
    const user = await openResources(PVE8, PVE8_RESOURCES);
    expect(
      screen.getByRole("columnheader", { name: "Restart / relocate" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("columnheader", { name: "Failback" }),
    ).not.toBeInTheDocument();
    // The cell after the counts is the comment, not a failback badge.
    const row = screen.getByText("vm:102").closest("tr");
    if (!(row instanceof HTMLElement)) throw new Error("no row for vm:102");
    const cells = within(row).getAllByRole("cell");
    expect(cells[5]).toHaveTextContent(/^0 \/ 1 \(default\)$/);
    expect(cells[6]).toHaveTextContent(/^—$/);

    await user.click(
      screen.getByRole("button", { name: "Edit resource vm:102" }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).queryByRole("switch", { name: "Failback" }),
    ).not.toBeInTheDocument();
    await user.type(within(dialog).getByLabelText("Comment"), "note");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(putMock.mock.calls[0]).toEqual([
      `/api/v1/clusters/${CLUSTER}/ha/resources/vm%3A102`,
      { comment: "note" },
    ]);
  });

  // The dialog must get the cluster's real version: hard-coding one would
  // send failback to PVE 8, or withhold it on PVE 9. Off is sent; on, the
  // default, is left unset.
  it.each([
    { version: PVE8, resources: PVE8_RESOURCES, failback: {} },
    { version: PVE9, resources: RESOURCES, failback: { failback: 0 } },
  ])(
    "creates through Add Resource with the failback $version allows",
    async ({ version, resources, failback }) => {
      const user = await openResources(version, resources);
      await user.click(screen.getByRole("button", { name: "Add resource" }));
      const dialog = await screen.findByRole("dialog");
      const [guestTrigger] = within(dialog).getAllByRole("combobox");
      if (!guestTrigger) throw new Error("guest select not rendered");
      await user.click(guestTrigger);
      await user.click(
        await screen.findByRole("option", { name: "vm:105 — linux05" }),
      );
      if (version === PVE9) {
        await user.click(
          within(dialog).getByRole("switch", { name: "Failback" }),
        );
      }
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      await waitFor(() => {
        expect(postMock).toHaveBeenCalledTimes(1);
      });
      expect(postMock.mock.calls[0]).toEqual([
        `/api/v1/clusters/${CLUSTER}/ha/resources`,
        { sid: "vm:105", state: "started", ...failback },
      ]);
    },
  );

  // The master entry's text after its parenthesis — the CRS mode and the load
  // imbalance (pve-ha-manager Status.pm) — is shown while the manager is
  // active, not only when it is not.
  it("shows the master's CRS line beside the master node", async () => {
    serve(
      RESOURCES,
      [],
      [
        {
          id: "master",
          type: "master",
          node: "pve-01",
          status:
            "pve-01 (active, Thu Nov 27 01:02:03 2026) - static load CRS (load imbalance: 12.3%)",
          timestamp: 1795000000,
        },
      ],
    );
    renderWithProviders(
      <ClusterHATab clusterId={CLUSTER} pveVersion={PVE9} />,
      { client: createTestQueryClient({ keepCache: true }), router: false },
    );
    expect(
      await screen.findByText(
        "Master node: pve-01 · static load CRS (load imbalance: 12.3%)",
      ),
    ).toBeInTheDocument();
  });

  // The PVE 8 group editor reads the groups again as it opens: on the app's
  // own cache times the listed digest (a) is stale, and the save sends the
  // fresh read's (b).
  it("edits a group from a fresh read, and sends its digest", async () => {
    let reads = 0;
    serve(PVE8_RESOURCES);
    const served = listMock.getMockImplementation();
    listMock.mockImplementation((path: string) => {
      if (path !== `/api/v1/clusters/${CLUSTER}/ha/groups`) {
        return served?.(path) as unknown;
      }
      reads += 1;
      return Promise.resolve([
        {
          group: "group01",
          nodes: "pve-01",
          restricted: 0,
          nofailback: 0,
          digest: reads === 1 ? "a" : "b",
        },
      ]);
    });
    const user = userEvent.setup();
    renderWithProviders(
      <ClusterHATab clusterId={CLUSTER} pveVersion={PVE8} />,
      { client: createAppQueryClient(), router: false },
    );
    await user.click(screen.getByRole("button", { name: "Groups / Rules" }));
    await user.click(
      await screen.findByRole("button", { name: "Edit group group01" }),
    );
    const dialog = await screen.findByRole("dialog");
    await user.click(
      await within(dialog).findByRole("button", { name: "Save" }),
    );

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(putMock.mock.calls[0]?.[1]).toMatchObject({ digest: "b" });
  });

  // PVE 8's group editor, as Proxmox's (Groups.pm, NodePrioritySelector.js):
  // Restricted and No failback, and the nodes with their priorities.
  it("edits a group's restriction and node priorities", async () => {
    serve(PVE8_RESOURCES);
    const served = listMock.getMockImplementation();
    listMock.mockImplementation((path: string) => {
      if (path === `/api/v1/clusters/${CLUSTER}/nodes`) {
        return Promise.resolve([
          { id: "node-1", name: "pve-01", pve_version: "" },
          { id: "node-2", name: "pve-02", pve_version: "" },
        ]);
      }
      if (path === `/api/v1/clusters/${CLUSTER}/ha/groups`) {
        return Promise.resolve([
          { group: "group01", nodes: "pve-01:2", restricted: 0, nofailback: 0 },
        ]);
      }
      return served?.(path) as unknown;
    });
    const user = userEvent.setup();
    renderWithProviders(
      <ClusterHATab clusterId={CLUSTER} pveVersion={PVE8} />,
      { client: createTestQueryClient({ keepCache: true }), router: false },
    );
    await user.click(screen.getByRole("button", { name: "Groups / Rules" }));
    await user.click(
      await screen.findByRole("button", { name: "Edit group group01" }),
    );
    const dialog = await screen.findByRole("dialog");
    const second = (await within(dialog).findByText("pve-02")).closest("tr");
    if (!(second instanceof HTMLElement)) throw new Error("no pve-02 row");
    await user.click(within(second).getByRole("checkbox"));
    const priority = within(second).getByRole("spinbutton");
    await user.clear(priority);
    await user.type(priority, "1");
    await user.click(
      within(dialog).getByRole("switch", { name: "Restricted" }),
    );
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(putMock.mock.calls[0]?.[1]).toMatchObject({
      restricted: 1,
      nofailback: 0,
      nodes: "pve-01:2,pve-02:1",
    });
  });

  it("offers no HA rules on PVE 8, which has no rules API, and offers groups", async () => {
    const user = await openResources(PVE8, PVE8_RESOURCES);
    await user.click(screen.getByRole("button", { name: "Groups / Rules" }));

    expect(
      await screen.findByText("HA rules require Proxmox VE 9.0 or newer."),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Add rule" }),
    ).not.toBeInTheDocument();
    expect(screen.getByText(/^HA groups/)).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Add group" }),
    ).toBeInTheDocument();
  });

  // Proxmox's State column: a rule with feasibility errors shows a warning,
  // which opens them as "option: message" (ha/RuleErrorsModal.js).
  it("shows a rule's feasibility errors from its State", async () => {
    serve(RESOURCES);
    const served = listMock.getMockImplementation();
    listMock.mockImplementation((path: string) =>
      path === `/api/v1/clusters/${CLUSTER}/ha/rules`
        ? Promise.resolve([
            {
              rule: "rule01",
              type: "node-affinity",
              resources: "vm:101",
              nodes: "pve-01",
              errors: {
                resources: [
                  "resource 'vm:101' is already used in another node affinity rule",
                ],
              },
            },
          ])
        : (served?.(path) as unknown),
    );
    const user = userEvent.setup();
    renderWithProviders(
      <ClusterHATab clusterId={CLUSTER} pveVersion={PVE9} />,
      { client: createTestQueryClient({ keepCache: true }), router: false },
    );
    await user.click(screen.getByRole("button", { name: "Groups / Rules" }));
    await user.click(
      await screen.findByRole("button", { name: "Errors of rule rule01" }),
    );

    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent("The HA rule has the following errors:");
    expect(dialog).toHaveTextContent(
      "resources: resource 'vm:101' is already used in another node affinity rule",
    );
  });

  it("offers HA rules on PVE 9, and no groups once they are migrated", async () => {
    const user = await openResources(PVE9, RESOURCES);
    await user.click(screen.getByRole("button", { name: "Groups / Rules" }));

    expect(
      await screen.findByRole("button", { name: "Add rule" }),
    ).toBeInTheDocument();
    expect(screen.getByText("No HA rules configured.")).toBeInTheDocument();
    expect(screen.queryByText(/^HA groups/)).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Add group" }),
    ).not.toBeInTheDocument();
  });

  // The version is "" until the cluster query resolves, and on a cluster that
  // never synced. Read as PVE 8, the tab told a PVE 9 cluster it was too old
  // for rules and offered group writes a migrated PVE 9 cluster refuses.
  it("says it is checking while the version is unknown, and offers no rule or group writes", async () => {
    const user = await openResources("", RESOURCES);
    await user.click(screen.getByRole("button", { name: "Groups / Rules" }));

    expect(
      await screen.findByText("Checking the cluster's Proxmox VE version…"),
    ).toBeInTheDocument();
    expect(
      screen.queryByText("HA rules require Proxmox VE 9.0 or newer."),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Add rule" }),
    ).not.toBeInTheDocument();
    // Nothing to list, so no groups card either — and so no Add Group.
    expect(screen.queryByText(/^HA groups/)).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Add group" }),
    ).not.toBeInTheDocument();
  });

  // A New group opened after an edit started from the edited group's fields
  // when the two dialogs shared them.
  it("opens Add Group empty after a group was edited", async () => {
    const user = await openResources(PVE8, PVE8_RESOURCES, [
      {
        group: "ha-group01",
        nodes: "pve-01:100",
        restricted: 0,
        nofailback: 0,
        comment: "rack A",
      },
    ]);
    await user.click(screen.getByRole("button", { name: "Groups / Rules" }));
    await user.click(
      await screen.findByRole("button", { name: "Edit group ha-group01" }),
    );
    expect(await screen.findByDisplayValue("rack A")).toBeInTheDocument();
    await user.keyboard("{Escape}");

    await user.click(screen.getByRole("button", { name: "Add group" }));

    expect(screen.getByPlaceholderText("mygroup")).toHaveValue("");
    expect(screen.queryByDisplayValue("rack A")).not.toBeInTheDocument();
  });

  it("lists existing groups while the version is unknown, without offering to add or edit one", async () => {
    const user = await openResources("", RESOURCES, [
      {
        group: "ha-group01",
        nodes: "pve-01:100,pve-02",
        restricted: 0,
        nofailback: 0,
      },
    ]);
    await user.click(screen.getByRole("button", { name: "Groups / Rules" }));

    expect(await screen.findByText("ha-group01")).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Add group" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Edit group ha-group01" }),
    ).not.toBeInTheDocument();
  });

  // Once PVE 9 migrated groups, the card points at Rules only for whoever may
  // write one: rules take manage:ha.
  it.each([false, true])(
    "on PVE 9 with a group left, points at Rules with manage:ha %s",
    async (manages) => {
      mockCanManage = manages;
      const user = await openResources(PVE9, RESOURCES, [
        { group: "ha-group01", nodes: "pve-01", restricted: 0, nofailback: 0 },
      ]);
      await user.click(screen.getByRole("button", { name: "Groups / Rules" }));

      expect(
        await screen.findByText(/Any existing groups are shown read-only/),
      ).toBeInTheDocument();
      expect(
        screen.queryByText(/Creating or editing groups is disabled/) !== null,
      ).toBe(manages);
    },
  );
});

describe("ClusterHATab — a State that stops the guest", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockCanManage = true;
  });

  it.each([
    { state: "stopped", says: "HA still moves it to another node, stopped." },
    { state: "disabled", says: "it is not moved to another node" },
  ])(
    "asks before setting $state, and sends it only on confirm",
    async ({ state, says }) => {
      const user = await openResources(PVE9, RESOURCES);
      const row = screen.getByText("vm:101").closest("tr");
      if (!(row instanceof HTMLElement)) throw new Error("no row for vm:101");
      await user.click(within(row).getByRole("combobox"));
      await user.click(await screen.findByRole("option", { name: state }));

      const dialog = await screen.findByRole("alertdialog");
      expect(
        within(dialog).getByRole("heading", {
          name: `Set vm:101 to ${state}?`,
        }),
      ).toBeInTheDocument();
      expect(dialog).toHaveTextContent(
        "HA shuts vm:101 down shortly after you confirm, if it is running",
      );
      expect(dialog).toHaveTextContent(says);
      expect(putMock).not.toHaveBeenCalled();

      await user.click(
        within(dialog).getByRole("button", { name: `Set to ${state}` }),
      );
      await waitFor(() => {
        expect(putMock).toHaveBeenCalledTimes(1);
      });
      expect(putMock.mock.calls[0]).toEqual([
        `/api/v1/clusters/${CLUSTER}/ha/resources/vm%3A101`,
        { state },
      ]);
    },
  );
});

describe("ClusterHATab — deleting a resource that is already gone", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockCanManage = true;
  });

  it("reads the list again when the resource it deletes is already gone", async () => {
    const user = await openResources(PVE9, RESOURCES);
    deleteMock.mockRejectedValue(
      new ApiClientError(404, { error: "not_found", message: "gone" }),
    );
    const reads = () =>
      listMock.mock.calls.filter(
        ([path]) => path === `/api/v1/clusters/${CLUSTER}/ha/resources`,
      ).length;
    const before = reads();
    await user.click(
      screen.getByRole("button", { name: "Delete resource vm:101" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: /^Delete/ }));

    await waitFor(() => {
      expect(reads()).toBeGreaterThan(before);
    });
  });
});

// The lists are not polled and a guest start or stop rewrites resources.cfg, so
// a grid control must send the digest of a read made when it was used.
describe("ClusterHATab — grid writes send a fresh digest", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockCanManage = true;
    mockCanExecute = true;
  });

  it("offers no state select without execute on the guest", async () => {
    mockCanExecute = false;
    await openResources(PVE9, RESOURCES);
    const row = screen.getByText("vm:101").closest("tr");
    if (!(row instanceof HTMLElement)) throw new Error("no row for vm:101");
    expect(within(row).queryByRole("combobox")).not.toBeInTheDocument();
  });

  it("sends the digest of the list read at the pick, not the one on screen", async () => {
    const user = await openResources(PVE9, RESOURCES);
    const served = listMock.getMockImplementation();
    listMock.mockImplementation((path: string) =>
      path === `/api/v1/clusters/${CLUSTER}/ha/resources`
        ? Promise.resolve(RESOURCES.map((r) => ({ ...r, digest: "fresh" })))
        : (served?.(path) as unknown),
    );
    const row = screen.getByText("vm:101").closest("tr");
    if (!(row instanceof HTMLElement)) throw new Error("no row for vm:101");
    await user.click(within(row).getByRole("combobox"));
    await user.click(await screen.findByRole("option", { name: "ignored" }));

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(putMock.mock.calls[0]?.[1]).toEqual({
      state: "ignored",
      digest: "fresh",
    });
  });

  it("sends the rules' fresh digest from the rule switch", async () => {
    const rule = { rule: "rule01", type: "node-affinity", resources: "vm:101" };
    serve(RESOURCES);
    const served = listMock.getMockImplementation();
    let digest = "old";
    listMock.mockImplementation((path: string) =>
      path === `/api/v1/clusters/${CLUSTER}/ha/rules`
        ? Promise.resolve([{ ...rule, nodes: "pve-01", digest }])
        : (served?.(path) as unknown),
    );
    const user = userEvent.setup();
    renderWithProviders(
      <ClusterHATab clusterId={CLUSTER} pveVersion={PVE9} />,
      { client: createTestQueryClient({ keepCache: true }), router: false },
    );
    await user.click(screen.getByRole("button", { name: "Groups / Rules" }));
    const toggle = await screen.findByRole("switch", {
      name: "Rule rule01 enabled",
    });
    digest = "fresh";
    await user.click(toggle);

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(putMock.mock.calls[0]?.[1]).toMatchObject({ digest: "fresh" });
  });
});
