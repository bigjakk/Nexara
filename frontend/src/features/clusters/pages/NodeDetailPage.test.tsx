import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { QueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { DisksTab } from "../components/node/NodeDisksTab";
import { FirewallTab } from "../components/node/NodeFirewallTab";
import { NetworkTab } from "../components/node/NodeNetworkTab";
import { NodePowerActions } from "../components/node/NodePowerActions";
import { ServicesTab } from "../components/node/NodeServicesTab";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const CLUSTER = "c1";
const NODE = "pve-01";

let api: ReturnType<typeof stubApi>;

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  grantPermissions();
});

/** An online node's disk list, read live as Proxmox's Disks view reads it. */
const LIVE_DISKS = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}/disks/list?include-partitions=1`;

/** An unused disk as the live disk list returns it, unless `extra` says. */
const disk = (dev: string, extra: Record<string, unknown> = {}) => ({
  dev_path: dev,
  model: "Example SSD",
  serial: "",
  size: 1_000_000_000_000,
  disk_type: "ssd",
  health: "PASSED",
  wearout: "",
  gpt: 0,
  used: "",
  rpm: 0,
  vendor: "",
  wwn: "",
  mounted: false,
  osdid: -1,
  osdid_list: [],
  transport: "",
  by_id_link: "",
  parent: "",
  journals: 0,
  db: 0,
  wal: 0,
  ...extra,
});

/** The disk table's row whose Device cell reads `dev`. */
function diskRow(dev: string): HTMLElement {
  const row = screen
    .getAllByRole("row")
    .find((r) => within(r).queryAllByRole("cell")[0]?.textContent === dev);
  if (!row) throw new Error(`no row for ${dev}`);
  return row;
}

describe("NodeDetailPage header — More actions", () => {
  beforeEach(() => {
    grantPermissions("manage:node");
  });

  // The rare and the disruptive actions sit behind a menu, whose items are
  // gone by the time a dialog shows: one must still ask, and send only then.
  it("Reboot asks first and sends only on confirm", async () => {
    api = stubApi({});
    const user = setupUser();
    renderWithProviders(
      <NodePowerActions
        clusterId={CLUSTER}
        clusterPveVersion=""
        nodeVersions={[]}
        nodeName={NODE}
        otherNodes={[]}
        inMaintenance={false}
        canReport={false}
      />,
    );

    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(await screen.findByRole("menuitem", { name: "Reboot" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(
      within(dialog).getByRole("heading", { name: `Reboot ${NODE}?` }),
    ).toBeInTheDocument();
    expect(api.writes()).toEqual([]);

    await user.click(within(dialog).getByRole("button", { name: "Reboot" }));
    await waitFor(() => {
      expect(api.writes()).toEqual([
        `POST /api/v1/clusters/${CLUSTER}/nodes/${NODE}/reboot`,
      ]);
    });
  });
});

describe("NodeDetailPage Disks tab — row actions", () => {
  beforeEach(() => {
    grantPermissions("manage:node");
  });

  // The action opens a confirmation from a row's menu: it must name the disk
  // whose menu it was, and send that disk and no other.
  it.each([
    {
      item: "Initialize with GPT",
      title: "Initialize /dev/sdb with GPT?",
      confirm: "Initialize",
      method: "POST",
      path: "initgpt",
    },
  ])(
    "$item asks first, naming the disk, and sends it only on confirm",
    async ({ item, title, confirm, method, path }) => {
      api = stubApi({
        [LIVE_DISKS]: listOf([disk("/dev/sda"), disk("/dev/sdb")]),
      });
      const user = setupUser();
      renderWithProviders(
        <DisksTab clusterId={CLUSTER} nodeId="n1" nodeName={NODE} isOnline />,
      );

      await user.click(
        await screen.findByRole("button", { name: "Actions for /dev/sdb" }),
      );
      await user.click(await screen.findByRole("menuitem", { name: item }));
      const dialog = await screen.findByRole("alertdialog");
      expect(
        within(dialog).getByRole("heading", { name: title }),
      ).toBeInTheDocument();
      expect(api.writes()).toEqual([]);

      await user.click(within(dialog).getByRole("button", { name: confirm }));
      const url = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}/disks/${path}`;
      await waitFor(() => {
        expect(api.writes()).toEqual([`${method} ${url}`]);
      });
      expect(bodiesOf(method, url)).toEqual([{ disk: "/dev/sdb" }]);
    },
  );

  // Proxmox initializes only an unused whole disk (Disks.pm initgpt refuses a
  // partition or a disk in use), and DiskList.js offers it for no other.
  it.each([
    { dev: "/dev/sda", offered: false, why: "a disk in use" },
    { dev: "/dev/sda1", offered: false, why: "a partition" },
    { dev: "/dev/sdb", offered: true, why: "an unused disk" },
  ])(
    "offers Initialize with GPT for $why: $offered",
    async ({ dev, offered }) => {
      stubApi({
        [LIVE_DISKS]: listOf([
          disk("/dev/sda", { used: "partitions", gpt: 1 }),
          disk("/dev/sda1", { disk_type: "partition", parent: "/dev/sda" }),
          disk("/dev/sdb"),
        ]),
      });
      const user = setupUser();
      renderWithProviders(
        <DisksTab clusterId={CLUSTER} nodeId="n1" nodeName={NODE} isOnline />,
      );

      await user.click(
        await screen.findByRole("button", { name: `Actions for ${dev}` }),
      );
      await screen.findByRole("menuitem", { name: /Wipe disk/ });
      expect(
        screen.queryByRole("menuitem", { name: "Initialize with GPT" }) !==
          null,
      ).toBe(offered);
    },
  );
});

describe("NodeDetailPage Disks tab — Proxmox's disk list", () => {
  // As Proxmox's Disks view (DiskList.js): a partition under its disk whatever
  // the list's order, Usage with the Ceph OSDs, Wearout as the endurance used.
  it("nests partitions, names an OSD's usage and shows wear used", async () => {
    stubApi({
      [LIVE_DISKS]: listOf([
        disk("/dev/sda", { used: "partitions", gpt: 1, wearout: "98" }),
        disk("/dev/sdb", { used: "LVM", osdid: 3, osdid_list: [3] }),
        disk("/dev/sda1", {
          disk_type: "partition",
          parent: "/dev/sda",
          used: "EFI",
          mounted: true,
        }),
      ]),
    });
    renderWithProviders(
      <DisksTab clusterId={CLUSTER} nodeId="n1" nodeName={NODE} isOnline />,
    );

    await screen.findByText("/dev/sda1");
    expect(
      screen
        .getAllByRole("row")
        .slice(1)
        .map((r) => within(r).getAllByRole("cell")[0]?.textContent),
    ).toEqual(["/dev/sda", "/dev/sda1", "/dev/sdb"]);
    expect(within(diskRow("/dev/sda")).getByText("2%")).toBeInTheDocument();
    expect(
      within(diskRow("/dev/sdb")).getByText("LVM, Ceph (OSD.3)"),
    ).toBeInTheDocument();
  });

  // Offline, the disks last collected: what only Proxmox can say is a dash.
  it("lists an offline node's stored disks, with a dash for Usage", async () => {
    stubApi({
      [`/api/v1/clusters/${CLUSTER}/nodes/n1/disks`]: listOf([
        {
          id: "d1",
          dev_path: "/dev/sda",
          model: "Example SSD",
          serial: "",
          size: 1_000_000_000_000,
          disk_type: "ssd",
          health: "PASSED",
          wearout: "98",
          rpm: 0,
          vendor: "",
          wwn: "",
        },
      ]),
    });
    renderWithProviders(
      <DisksTab
        clusterId={CLUSTER}
        nodeId="n1"
        nodeName={NODE}
        isOnline={false}
      />,
    );

    await screen.findByText("/dev/sda");
    const cells = within(diskRow("/dev/sda")).getAllByRole("cell");
    expect(cells[2]).toHaveTextContent("—");
    expect(within(diskRow("/dev/sda")).getByText("2%")).toBeInTheDocument();
  });
});

describe("NodeDetailPage Disks tab — Wipe disk", () => {
  // Proxmox allows wipedisk only for root@pam; a token always gets a 403.
  it("is disabled, with the root@pam reason", async () => {
    grantPermissions("manage:node");
    api = stubApi({ [LIVE_DISKS]: listOf([disk("/dev/sda")]) });
    const user = setupUser();
    renderWithProviders(
      <DisksTab clusterId={CLUSTER} nodeId="n1" nodeName={NODE} isOnline />,
    );

    await user.click(
      await screen.findByRole("button", { name: "Actions for /dev/sda" }),
    );
    const item = await screen.findByRole("menuitem", { name: /Wipe disk/ });
    expect(item).toHaveAttribute("aria-disabled", "true");
    expect(item).toHaveTextContent("only for root@pam");
  });
});

describe("NodeDetailPage Network tab — deleting an interface", () => {
  const NET = `/api/v1/clusters/${CLUSTER}/networks/${NODE}`;

  beforeEach(() => {
    grantPermissions("manage:network", "delete:network");
  });

  async function openDeleteFor(iface: string) {
    api = stubApi({
      [NET]: listOf([
        { iface: "vmbr0", type: "bridge", active: 1, autostart: 1 },
        { iface: "vmbr1", type: "bridge", active: 1, autostart: 1 },
      ]),
    });
    const user = userEvent.setup();
    renderWithProviders(<NetworkTab clusterId={CLUSTER} nodeName={NODE} />);
    await user.click(
      await screen.findByRole("button", { name: `Delete ${iface}` }),
    );
    return { user, dialog: await screen.findByRole("alertdialog") };
  }

  it("asks first, naming the interface, and sends nothing", async () => {
    const { dialog } = await openDeleteFor("vmbr1");

    expect(
      within(dialog).getByRole("heading", {
        name: `Delete interface vmbr1 on ${NODE}?`,
      }),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent(
      `Proxmox removes the configuration of vmbr1 from the pending network configuration of ${NODE}.`,
    );
    expect(api.writes()).toEqual([]);
  });

  it("Cancel sends nothing", async () => {
    const { user, dialog } = await openDeleteFor("vmbr1");

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));

    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(api.writes()).toEqual([]);
  });

  it("confirming sends one DELETE for that interface", async () => {
    const { user, dialog } = await openDeleteFor("vmbr1");

    await user.click(
      within(dialog).getByRole("button", { name: "Delete interface" }),
    );

    await waitFor(() => {
      expect(api.writes()).toEqual([`DELETE ${NET}/vmbr1`]);
    });
  });
});

describe("NodeDetailPage Firewall tab — deleting a rule", () => {
  const RULES = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}/firewall/rules`;
  const RULES_KEY = ["clusters", CLUSTER, "nodes", NODE, "firewall", "rules"];
  // One digest of the whole list, stamped on every rule, as Proxmox lists it.
  const DIGEST = "89abcdef0123456789abcdef0123456789abcdef";
  const LIST = [
    {
      pos: 0,
      type: "in",
      action: "ACCEPT",
      macro: "SSH",
      enable: 1,
      comment: "admin ssh",
      digest: DIGEST,
    },
    {
      pos: 1,
      type: "in",
      action: "DROP",
      proto: "udp",
      source: "192.0.2.50",
      dport: "161",
      enable: 1,
      comment: "no snmp",
      digest: DIGEST,
    },
  ];
  let qc: QueryClient;

  beforeEach(() => {
    grantPermissions("delete:network");
  });

  async function openDeleteFor(pos: number) {
    api = stubApi({ [RULES]: listOf(LIST) });
    qc = createTestQueryClient({ keepCache: true });
    const user = userEvent.setup();
    renderWithProviders(<FirewallTab clusterId={CLUSTER} nodeName={NODE} />, {
      client: qc,
    });
    await user.click(
      await screen.findByRole("button", {
        name: `Delete rule ${String(pos)}`,
      }),
    );
    return { user, dialog: await screen.findByRole("alertdialog") };
  }

  it("asks first, naming the rule at that position, and sends nothing", async () => {
    const { dialog } = await openDeleteFor(1);

    expect(
      within(dialog).getByRole("heading", {
        name: "Delete firewall rule #1?",
      }),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent(
      'in DROP, proto udp, source 192.0.2.50, dest any, dport 161, comment "no snmp"',
    );
    expect(dialog).not.toHaveTextContent("admin ssh");
    expect(dialog).toHaveTextContent(`the rule list of node ${NODE}`);
    expect(api.writes()).toEqual([]);
  });

  it("Cancel sends nothing", async () => {
    const { user, dialog } = await openDeleteFor(1);

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));

    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(api.writes()).toEqual([]);
  });

  it("confirming sends one DELETE for the rule the dialog named, carrying the list's digest", async () => {
    const { user, dialog } = await openDeleteFor(1);

    await user.click(
      within(dialog).getByRole("button", { name: "Delete rule" }),
    );

    await waitFor(() => {
      expect(api.writes()).toEqual([`DELETE ${RULES}/1?digest=${DIGEST}`]);
    });
    expect(toast.error).not.toHaveBeenCalled();
  });

  it("on a 409 says the node's list changed and reloads it", async () => {
    const { user, dialog } = await openDeleteFor(1);
    const gets = () => api.sent.filter((r) => r === `GET ${RULES}`).length;
    const before = gets();
    // The reload is held until released, to see the Delete buttons stay
    // disabled while it is in flight: the mutation settles only once the
    // fresh list is in, since every position may have moved.
    let release = () => {};
    const gate = new Promise<void>((r) => {
      release = r;
    });
    let held = 0;
    const inner = globalThis.fetch;
    vi.stubGlobal("fetch", (input: RequestInfo | URL, init?: RequestInit) => {
      if ((init?.method ?? "GET") === "GET" && input === RULES) {
        held++;
        return gate.then(() => inner(input, init));
      }
      if (init?.method === "DELETE") {
        // apiClient always passes the path as a string.
        api.sent.push(`DELETE ${typeof input === "string" ? input : "?"}`);
        return Promise.resolve(
          new Response(
            JSON.stringify({
              error: "conflict",
              message: "The firewall rule list changed since it was loaded",
            }),
            { status: 409, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      return inner(input, init);
    });

    await user.click(
      within(dialog).getByRole("button", { name: "Delete rule" }),
    );

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledTimes(1);
    });
    expect(vi.mocked(toast.error).mock.calls[0]?.[0]).toBe(
      `Nothing was deleted: the rule list of node ${NODE} changed since it was loaded, so Proxmox refused the change. The list has been reloaded — check it and try again.`,
    );
    await waitFor(() => {
      expect(held).toBe(1);
    });
    // Give React time to render whatever a settled mutation would render.
    await new Promise((r) => setTimeout(r, 100));
    expect(
      screen.getByRole("button", { name: "Delete rule 0" }),
    ).toBeDisabled();

    release();
    await waitFor(() => {
      expect(gets()).toBe(before + 1);
    });
    await waitFor(() => {
      expect(
        screen.getByRole("button", { name: "Delete rule 0" }),
      ).toBeEnabled();
    });
    expect(api.writes()).toEqual([`DELETE ${RULES}/1?digest=${DIGEST}`]);
  });

  it("refuses to send when position 1 now holds a different rule, and says so", async () => {
    const { user, dialog } = await openDeleteFor(1);

    qc.setQueryData(
      RULES_KEY,
      LIST.map((r) => (r.pos === 1 ? { ...r, dport: "162" } : r)),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Delete rule" }),
    );

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledTimes(1);
    });
    expect(vi.mocked(toast.error).mock.calls[0]?.[0]).toContain(
      `Nothing was deleted: the rule list of node ${NODE} changed`,
    );
    expect(api.writes()).toEqual([]);
  });

  it("keeps the Delete buttons disabled until the list is refetched", async () => {
    const { user, dialog } = await openDeleteFor(1);

    let release = () => {};
    const gate = new Promise<void>((r) => {
      release = r;
    });
    let held = 0;
    const inner = globalThis.fetch;
    vi.stubGlobal("fetch", (input: RequestInfo | URL, init?: RequestInit) => {
      if ((init?.method ?? "GET") === "GET" && input === RULES) {
        held++;
        return gate.then(() => inner(input, init));
      }
      return inner(input, init);
    });

    await user.click(
      within(dialog).getByRole("button", { name: "Delete rule" }),
    );
    await waitFor(() => {
      expect(held).toBe(1);
    });
    // The refetch is in flight; give React time to render whatever the
    // settled delete would render.
    await new Promise((r) => setTimeout(r, 100));
    expect(
      screen.getByRole("button", { name: "Delete rule 0" }),
    ).toBeDisabled();

    release();
    await waitFor(() => {
      expect(
        screen.getByRole("button", { name: "Delete rule 0" }),
      ).toBeEnabled();
    });
  });
});

// The node tabs' disruptive one-click actions now ask first. Each case opens
// the confirmation, checks it names the node and what happens, and that the
// request goes out only on confirm.
describe("NodeDetailPage Network tab — Apply Config and Revert", () => {
  const NET = `/api/v1/clusters/${CLUSTER}/networks/${NODE}`;

  beforeEach(() => {
    grantPermissions("manage:network", "delete:network");
  });

  it.each([
    {
      button: "Apply config",
      title: `Apply the pending network changes on ${NODE}?`,
      says: "can lose its network connection, Nexara's included",
      sends: `POST ${NET}/apply`,
    },
    {
      button: "Revert",
      title: `Discard the pending network changes on ${NODE}?`,
      says: "The running network does not change.",
      sends: `POST ${NET}/revert`,
    },
  ])(
    "$button asks first and sends only on confirm",
    async ({ button, title, says, sends }) => {
      api = stubApi({
        [NET]: listOf([]),
        [`${NET}/pending`]: { pending: true, diff: "+auto vmbr1" },
      });
      const user = setupUser();
      renderWithProviders(<NetworkTab clusterId={CLUSTER} nodeName={NODE} />);

      // Offered once the node has answered that it has pending changes.
      const control = await screen.findByRole("button", { name: button });
      await waitFor(() => {
        expect(control).toBeEnabled();
      });
      await user.click(control);
      const dialog = await screen.findByRole("alertdialog");
      expect(
        within(dialog).getByRole("heading", { name: title }),
      ).toBeInTheDocument();
      expect(dialog).toHaveTextContent(says);
      expect(api.writes()).toEqual([]);

      await user.click(within(dialog).getByRole("button", { name: button }));
      await waitFor(() => {
        expect(api.writes()).toEqual([sends]);
      });
    },
  );
});

describe("NodeDetailPage Firewall tab — a rule that drops all inbound traffic", () => {
  const RULES = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}/firewall/rules`;

  beforeEach(() => {
    grantPermissions("manage:network");
  });

  // An enabled inbound DROP that names nothing matches every packet to the
  // node: adding one asks first, and it is sent only on confirm.
  it("asks before adding an enabled drop-all, and adds it only on confirm", async () => {
    api = stubApi({ [RULES]: listOf([]) });
    const user = setupUser();
    renderWithProviders(<FirewallTab clusterId={CLUSTER} nodeName={NODE} />);

    await user.click(await screen.findByRole("button", { name: "Add rule" }));
    const editor = await screen.findByRole("dialog");
    await user.click(within(editor).getByRole("combobox", { name: "Action" }));
    await user.click(await screen.findByRole("option", { name: "DROP" }));
    await user.click(within(editor).getByLabelText("Enable"));
    await user.click(within(editor).getByRole("button", { name: "Add" }));

    const confirm = await screen.findByRole("alertdialog");
    expect(
      within(confirm).getByRole("heading", {
        name: `Block all inbound traffic to ${NODE}?`,
      }),
    ).toBeInTheDocument();
    expect(api.writes()).toEqual([]);
    await user.click(
      within(confirm).getByRole("button", { name: "Add it anyway" }),
    );
    await waitFor(() => {
      expect(api.writes()).toEqual([`POST ${RULES}`]);
    });
    expect(bodiesOf("POST", RULES)).toEqual([
      { type: "in", action: "DROP", enable: 1 },
    ]);
  });
});

describe("NodeDetailPage Services tab — Stop and Restart", () => {
  const SERVICES = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}/services`;
  // A service as Proxmox lists it (pve-manager PVE/API2/Services.pm index).
  const svc = (service: string, state: string, unit = "enabled") => ({
    service,
    name: service,
    desc: `${service} daemon`,
    state,
    "unit-state": unit,
    "active-state": state === "running" ? "active" : "inactive",
  });

  beforeEach(() => {
    grantPermissions("manage:node");
  });

  // The second row is the one acted on, so an action sent for the first
  // shows. Restart sends reload, as Proxmox's own Restart does.
  it.each([
    {
      button: "Stop",
      says: "it stays stopped until it is started again",
      sends: `POST ${SERVICES}/pvestatd/stop`,
    },
    {
      button: "Restart",
      says: "or restarts it if it cannot reload",
      sends: `POST ${SERVICES}/pvestatd/reload`,
    },
  ])(
    "$button asks first and sends only on confirm",
    async ({ button, says, sends }) => {
      api = stubApi(
        {
          [SERVICES]: listOf([
            svc("cron", "running"),
            svc("pvestatd", "running"),
          ]),
        },
        { [sends]: { status: "ok", upid: "UPID:pve-01:0:0:0:srv::" } },
      );
      const user = setupUser();
      renderWithProviders(<ServicesTab clusterId={CLUSTER} nodeName={NODE} />);

      const row = (await screen.findByText("pvestatd")).closest("tr");
      if (!(row instanceof HTMLElement)) throw new Error("no row for pvestatd");
      await user.click(within(row).getByRole("button", { name: button }));
      const dialog = await screen.findByRole("alertdialog");
      expect(
        within(dialog).getByRole("heading", {
          name: `${button} pvestatd on ${NODE}?`,
        }),
      ).toBeInTheDocument();
      expect(dialog).toHaveTextContent(says);
      expect(api.writes()).toEqual([]);

      await user.click(within(dialog).getByRole("button", { name: button }));
      await waitFor(() => {
        expect(api.writes()).toEqual([sends]);
      });
    },
  );

  // The action only queues a task: the list must be read again when the task
  // has ended, or it keeps showing the unit mid-reload.
  it("reads the services again when the action's task has ended", async () => {
    const UPID = "UPID:pve-01:0:0:0:srvreload:pvestatd:alice@pve:";
    api = stubApi(
      {
        [SERVICES]: listOf([svc("pvestatd", "running")]),
        [`/api/v1/clusters/${CLUSTER}/tasks/${encodeURIComponent(UPID)}`]: {
          status: "stopped",
          exit_status: "OK",
        },
      },
      { [`POST ${SERVICES}/pvestatd/reload`]: { status: "ok", upid: UPID } },
    );
    const user = setupUser();
    renderWithProviders(<ServicesTab clusterId={CLUSTER} nodeName={NODE} />);
    const row = (await screen.findByText("pvestatd")).closest("tr");
    if (!(row instanceof HTMLElement)) throw new Error("no row for pvestatd");
    await user.click(within(row).getByRole("button", { name: "Restart" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Restart" }));
    // The first read, the one after the POST, and the one the task's end adds.
    await waitFor(() => {
      expect(api.sent.filter((r) => r === `GET ${SERVICES}`)).toHaveLength(3);
    });
  });

  // Proxmox's stop task refuses pveproxy, pvedaemon and pve-cluster, so a
  // Stop there could only fail after a confirmation saying it would stop.
  it("offers Restart but no Stop for a service Proxmox will not stop", async () => {
    api = stubApi({
      [SERVICES]: listOf([
        {
          service: "pveproxy",
          name: "pveproxy",
          desc: "PVE API Proxy Server",
          state: "running",
        },
      ]),
    });
    renderWithProviders(<ServicesTab clusterId={CLUSTER} nodeName={NODE} />);

    const row = (await screen.findByText("pveproxy")).closest("tr");
    if (!(row instanceof HTMLElement)) throw new Error("no row for pveproxy");
    expect(
      within(row).getByRole("button", { name: "Restart" }),
    ).toBeInTheDocument();
    expect(
      within(row).queryByRole("button", { name: "Stop" }),
    ).not.toBeInTheDocument();
  });

  // As Proxmox's view: a unit that is not installed is hidden while "Show only
  // installed services" is ticked and left out of the count; neither it nor a
  // masked one is offered Start.
  it.each([
    {
      unit: "not-found",
      hidden: true,
      count: "1 services, all running",
      label: "not installed",
    },
    {
      unit: "masked",
      hidden: false,
      count: "1 of 2 running",
      label: "disabled",
    },
  ])(
    "shows a $unit unit as $label, with no Start",
    async ({ unit, hidden, count, label }) => {
      stubApi({
        [SERVICES]: listOf([
          svc("cron", "running"),
          svc("spiceproxy", "dead", unit),
        ]),
      });
      const user = setupUser();
      renderWithProviders(<ServicesTab clusterId={CLUSTER} nodeName={NODE} />);

      await screen.findByText("cron");
      expect(screen.getByText(count)).toBeInTheDocument();
      expect(screen.queryByText("spiceproxy") === null).toBe(hidden);
      if (hidden) {
        await user.click(
          screen.getByRole("checkbox", {
            name: "Show only installed services",
          }),
        );
      }
      const row = (await screen.findByText("spiceproxy")).closest("tr");
      if (!(row instanceof HTMLElement)) {
        throw new Error("no row for spiceproxy");
      }
      expect(row).toHaveTextContent(label);
      expect(within(row).queryByRole("button", { name: "Start" })).toBeNull();
    },
  );

  it("offers a service's System log only with manage:node", async () => {
    grantPermissions("view:node");
    api = stubApi({ [SERVICES]: listOf([svc("pvestatd", "running")]) });
    renderWithProviders(<ServicesTab clusterId={CLUSTER} nodeName={NODE} />);

    await screen.findByText("pvestatd");
    expect(screen.queryByRole("button", { name: "System log" })).toBeNull();
  });

  // A node from pve-manager 9.2.4 has the journal's unit filter; an older one
  // has the syslog reader, which takes the service instead. The journal logs
  // postfix under its full unit name only.
  it.each([
    {
      version: "pve-manager/9.3.1/0123abcd",
      route: "journal",
      param: "unit",
      sent: "postfix.service",
    },
    {
      version: "pve-manager/9.2.3/0123abcd",
      route: "syslog",
      param: "service",
      sent: "postfix",
    },
  ])(
    "opens a service's System log through the $route, filtered to it",
    async ({ version, route, param, sent }) => {
      api = stubApi({
        [SERVICES]: listOf([svc("postfix", "running")]),
        [`/api/v1/clusters/${CLUSTER}/nodes`]: listOf([
          { id: "n1", name: NODE, pve_version: version },
        ]),
      });
      const user = setupUser();
      renderWithProviders(<ServicesTab clusterId={CLUSTER} nodeName={NODE} />);

      const row = (await screen.findByText("postfix")).closest("tr");
      if (!(row instanceof HTMLElement)) throw new Error("no row for postfix");
      await user.click(within(row).getByRole("button", { name: "System log" }));
      await screen.findByRole("dialog", { name: "System log: postfix" });
      const prefix = `GET /api/v1/clusters/${CLUSTER}/nodes/${NODE}/${route}?`;
      await waitFor(() => {
        // Every read of the lines; the one of the identifiers is not filtered.
        const filters = api.sent
          .filter((r) => r.startsWith(prefix) && !r.includes("identifiers=1"))
          .map((r) => new URLSearchParams(r.slice(prefix.length)).get(param));
        expect([...new Set(filters)]).toEqual([sent]);
      });
    },
  );
});

// Each tab offers its writes only to a role holding what their routes take:
// the disk and local-storage writes, and a service's Start, Restart and Stop,
// take manage:node; adding a node's firewall rule takes manage:network and
// deleting one delete:network.
describe("NodeDetailPage tabs — writes offered only with their permission", () => {
  const NODE_PATH = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}`;
  const TABS = [
    {
      tab: "Disks",
      permission: "manage:node",
      reads: {
        [LIVE_DISKS]: listOf([disk("/dev/sdb")]),
        [`${NODE_PATH}/disks/zfs`]: listOf([
          {
            name: "store01",
            size: 1,
            alloc: 0,
            free: 1,
            frag: 0,
            dedup: 1,
            health: "ONLINE",
          },
        ]),
        [`${NODE_PATH}/disks/lvm`]: listOf([
          {
            name: "store02",
            size: 1,
            free: 1,
            pv_count: 0,
            lv_count: 0,
            pvs: [],
          },
        ]),
        [`${NODE_PATH}/disks/lvmthin`]: listOf([
          {
            lv: "store03",
            vg: "store04",
            lv_size: 1,
            used: 0,
            metadata_size: 1,
            metadata_used: 0,
            data_percent: 0,
          },
        ]),
      },
      ui: <DisksTab clusterId={CLUSTER} nodeId="n1" nodeName={NODE} isOnline />,
      shown: ["/dev/sdb", "store01", "store02", "store03"],
      writes: [
        "Actions for /dev/sdb",
        "Create ZFS",
        "Destroy pool store01",
        "Create LVM",
        "Destroy volume group store02",
        "Create LVM-thin",
        "Destroy thin pool store04/store03",
        "Create directory",
      ],
    },
    {
      tab: "Services",
      permission: "manage:node",
      reads: {
        [`${NODE_PATH}/services`]: listOf([
          { service: "cron", name: "cron", desc: "Cron", state: "running" },
          { service: "chrony", name: "chrony", desc: "NTP", state: "dead" },
        ]),
      },
      ui: <ServicesTab clusterId={CLUSTER} nodeName={NODE} />,
      shown: ["cron", "chrony"],
      writes: ["Restart", "Stop", "Start"],
    },
    ...[
      {
        permission: "manage:network",
        writes: [
          "Add rule",
          "Insert security group",
          "Move rule 0 up",
          "Move rule 0 down",
          "Edit rule 0",
          "Copy rule 0",
        ],
      },
      { permission: "delete:network", writes: ["Delete rule 0"] },
    ].map(({ permission, writes }) => ({
      tab: `Firewall, ${permission}`,
      permission,
      reads: {
        [`${NODE_PATH}/firewall/rules`]: listOf([
          { pos: 0, type: "in", action: "ACCEPT", enable: 1, comment: "ssh" },
        ]),
      },
      ui: <FirewallTab clusterId={CLUSTER} nodeName={NODE} />,
      shown: ["ssh"],
      writes,
    })),
  ];

  describe.each(TABS)("$tab", ({ permission, reads, ui, shown, writes }) => {
    it.each([false, true])(
      `offers its writes only with ${permission}: granted %s`,
      async (granted) => {
        grantPermissions(...(granted ? [permission] : []));
        stubApi(reads);
        renderWithProviders(ui);

        for (const text of shown) await screen.findByText(text);
        expect(
          writes.filter(
            (name) => screen.queryByRole("button", { name }) !== null,
          ),
        ).toEqual(granted ? writes : []);
      },
    );
  });
});
