import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useQuery } from "@tanstack/react-query";
import { renderWithProviders } from "@/test/test-utils";
import { fill } from "@/test/user";
import { makeStorage } from "@/test/storage.fixtures";
import type { StorageResponse } from "@/types/api";
import type { GuestNetworkInterface } from "../api/vm-queries";
import { ContainerResourcesPanel } from "./ContainerResourcesPanel";
import { grantPermissions } from "@/test/permissions";

interface PanelState {
  config: Record<string, unknown>;
  saved: Record<string, unknown> | undefined;
  /** What the mutation reports the last Save failed with. */
  saveError: Error | null;
  storage: StorageResponse[];
  /** What useContainerInterfaces answers. */
  interfaces: {
    data: GuestNetworkInterface[] | undefined;
    isError: boolean;
    error: Error | null;
  };
  /** What useClusterNodes answers. */
  nodes: { name: string; pve_version: string }[];
  /** What useContainerPending answers. */
  pending: { key: string; value?: string; pending?: string }[];
  /** What the Revert mutation reports as its failure. */
  revertError: Error | null;
  /** How many times the config query's function has run. */
  configReads: number;
}

const state = vi.hoisted<PanelState>(() => ({
  config: {},
  saved: undefined,
  saveError: null,
  storage: [],
  interfaces: { data: undefined, isError: false, error: null },
  nodes: [],
  pending: [],
  revertError: null,
  configReads: 0,
}));

vi.mock("../api/vm-queries", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../api/vm-queries")>();
  return {
    ...actual,
    // A real query, seeded so the data is there on the first render: the
    // panel also reads it straight from the cache when it checks a Save.
    useContainerConfig: (clusterId: string, ctId: string) =>
      useQuery({
        queryKey: actual.containerConfigKey(clusterId, ctId),
        queryFn: () => {
          state.configReads += 1;
          return state.config;
        },
        initialData: state.config,
      }),
    useContainerPending: () => ({ data: state.pending }),
    useRevertContainerConfig: () => ({
      mutateAsync: (vars: Record<string, unknown>) => {
        state.saved = vars;
        return Promise.resolve({ status: "ok" });
      },
      isPending: false,
      isError: state.revertError !== null,
      error: state.revertError,
      reset: () => undefined,
    }),
    useSetResourceConfig: () => ({
      mutateAsync: (vars: Record<string, unknown>) => {
        state.saved = vars;
        return Promise.resolve({ status: "ok" });
      },
      isPending: false,
      isError: state.saveError !== null,
      error: state.saveError,
      reset: () => {
        state.saveError = null;
      },
    }),
  };
});

vi.mock("../api/container-interfaces-queries", () => ({
  useContainerInterfaces: () => state.interfaces,
}));

vi.mock("@/features/clusters/api/cluster-queries", async (importOriginal) => {
  const actual =
    await importOriginal<
      typeof import("@/features/clusters/api/cluster-queries")
    >();
  return {
    ...actual,
    useNodeBridges: () => ({ data: [] }),
    useClusterNodes: () => ({ data: state.nodes }),
  };
});

vi.mock("@/features/storage/api/storage-queries", async (importOriginal) => {
  const actual =
    await importOriginal<
      typeof import("@/features/storage/api/storage-queries")
    >();
  return { ...actual, useClusterStorage: () => ({ data: state.storage }) };
});

const defaultProps = {
  clusterId: "c1",
  ctId: "ct-1",
  ctStatus: "stopped",
  nodeName: "pve1",
};

// The tab's edits take this; without it the tab is read-only.
beforeEach(() => {
  grantPermissions("manage:container", "execute:container");
  state.saveError = null;
  state.storage = [];
  state.interfaces = { data: undefined, isError: false, error: null };
  state.nodes = [];
  state.pending = [];
  state.revertError = null;
  state.configReads = 0;
});

// A Viewer got every field, Add network interface, Resize and Save, each
// answering 403. The volume move takes execute:container, not manage.
it.each([
  [["view:container"], false],
  [["view:container", "execute:container"], true],
])(
  "with %j shows the resources read-only, offering a move: %s",
  (permissions, move) => {
    grantPermissions(...permissions);
    state.config = {
      hostname: "linux01",
      cores: 2,
      memory: 1024,
      rootfs: "store01:vm-200-disk-0,size=8G",
    };
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);

    expect(screen.getByRole("spinbutton", { name: "Cores" })).toBeDisabled();
    for (const name of [
      "Add network interface",
      "Add mount point",
      "Save changes",
    ]) {
      expect(screen.queryByRole("button", { name })).toBeNull();
    }
    // The root disk's options open to be read, without the resize.
    fireEvent.click(screen.getByRole("button", { name: "Show rootfs" }));
    expect(screen.queryByRole("button", { name: "Resize" })).toBeNull();
    expect(
      screen.queryByRole("button", {
        name: "Move rootfs to another storage",
      }) !== null,
    ).toBe(move);
  },
);

/** The row of the device whose config key is `key`: the key's parent. */
function deviceRow(key: string): HTMLElement {
  const row = screen.getByText(key, { exact: true }).parentElement;
  if (!row) throw new Error(`no row for ${key}`);
  return row;
}

describe("ContainerResourcesPanel mount points", () => {
  beforeEach(() => {
    state.saved = undefined;
    state.config = {
      hostname: "linux01",
      memory: 1024,
      rootfs: "store01:vm-9991-disk-0,size=8G",
    };
  });

  // A missing backup= is off: Proxmox backs a volume mount point up only
  // with backup=1.
  it("says in backups only of a mount point Proxmox backs up", () => {
    state.config = {
      ...state.config,
      mp0: "store01:vm-9991-disk-1,mp=/data,size=8G",
      mp1: "store01:vm-9991-disk-2,mp=/srv,backup=1,size=8G",
    };
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    expect(within(deviceRow("mp0")).queryByText("in backups")).toBeNull();
    expect(within(deviceRow("mp1")).getByText("in backups")).toBeVisible();
  });

  // Built in place on the stored value, the rest of which goes back as it is.
  it("sends Read-only and noatime within the mount point they were read from", async () => {
    state.config = {
      ...state.config,
      mp0: "store01:vm-9991-disk-1,mp=/data,size=8G",
    };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    await user.click(screen.getByRole("button", { name: "Edit mp0" }));
    await user.click(screen.getByRole("checkbox", { name: "Read-only" }));
    await user.click(screen.getByRole("checkbox", { name: "noatime" }));
    await user.click(screen.getByRole("button", { name: /save/i }));
    expect(state.saved?.["fields"]).toEqual({
      mp0: "store01:vm-9991-disk-1,mp=/data,size=8G,mountoptions=noatime,ro=1",
    });
  });

  it("sends an ID map added in the mount point's ID mapping", async () => {
    state.config = {
      ...state.config,
      unprivileged: 1,
      mp0: "store01:vm-9991-disk-1,mp=/data,size=8G",
    };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    await user.click(screen.getByRole("button", { name: "Edit mp0" }));
    await user.click(screen.getByRole("button", { name: "Add map" }));
    fill(screen.getByRole("spinbutton", { name: "Container ID" }), "0");
    fill(screen.getByRole("spinbutton", { name: "Host ID" }), "1000");
    fill(screen.getByRole("spinbutton", { name: "Range size" }), "1");
    await user.click(screen.getByRole("button", { name: /save/i }));
    expect(state.saved?.["fields"]).toEqual({
      mp0: "store01:vm-9991-disk-1,mp=/data,size=8G,idmap=u:0:1000:1",
    });
  });

  // delete=mpN, after which Proxmox keeps a volume as an unusedN. A bind
  // mount, which only root@pam can add, is asked about first.
  it("detaches a volume, and removes a bind mount once asked, on Save", async () => {
    state.config = {
      ...state.config,
      mp0: "store01:vm-9991-disk-1,mp=/data,size=8G",
      mp1: "/mnt/shared,mp=/shared",
    };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    await user.click(screen.getByRole("button", { name: "Detach mp0" }));
    expect(
      within(deviceRow("mp0")).getByText(
        "Its volume stays as an unused volume.",
      ),
    ).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Remove mp1" }));
    const dialog = screen.getByRole("alertdialog");
    expect(dialog).toHaveTextContent("Only root@pam can add it back.");
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));
    await user.click(screen.getByRole("button", { name: /save/i }));
    expect(state.saved?.["fields"]).toEqual({ delete: "mp0,mp1" });
  });

  // Proxmox's Add Mount Point: the first free ID, a store that takes container
  // volumes (Move lists the same ones), 8 GiB and Backup ticked.
  it("adds a mount point on a store for container volumes, as Proxmox's Add does", async () => {
    state.storage = [
      makeStorage({
        storage: "store01",
        content: "rootdir,images",
        shared: true,
      }),
      makeStorage({
        id: "s2",
        storage: "store02",
        content: "images",
        shared: true,
      }),
    ];
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    await user.click(screen.getByRole("button", { name: "Add mount point" }));
    const storage = screen.getByRole("combobox", { name: "Storage" });
    expect(
      within(storage)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["store01"]);
    fill(screen.getByRole("textbox", { name: "Path" }), "/data");
    await user.click(screen.getByRole("button", { name: /save/i }));
    expect(state.saved?.["fields"]).toEqual({
      mp0: "store01:8,mp=/data,backup=1",
    });
  });

  // write_pct_config drops an unusedN whose volume a mount point now uses, so
  // the Save's result no longer lists it.
  it("attaches an unused volume, which then leaves the unused list", async () => {
    state.config = { ...state.config, unused0: "store01:vm-9991-disk-2" };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    await user.click(screen.getByRole("button", { name: "Attach" }));
    fill(screen.getByRole("textbox", { name: "Path" }), "/data");
    await user.click(screen.getByRole("button", { name: /save/i }));
    expect(state.saved?.["fields"]).toEqual({
      mp0: "store01:vm-9991-disk-2,mp=/data,backup=1",
    });
    await waitFor(() => {
      expect(screen.queryByText("unused0")).toBeNull();
    });
  });

  // Proxmox refuses any volume change under protection; only root@pam sets a
  // bind mount; and a volume not yet allocated, sent again, is allocated twice.
  it.each([
    [
      "protection is on",
      { protection: 1, mp0: "store01:vm-9991-disk-1,mp=/data,size=8G" },
      "Protection is on; Proxmox refuses volume changes.",
      true,
    ],
    [
      "it is a bind mount",
      { mp0: "/mnt/shared,mp=/shared" },
      "Only root@pam can change it.",
      false,
    ],
    [
      "Proxmox has yet to allocate it",
      { mp0: "store01:8,mp=/data,backup=1" },
      "Waiting for the volume",
      false,
    ],
  ])("changes nothing on mp0 while %s", async (_name, stored, note, opens) => {
    state.config = { ...state.config, ...stored };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    expect(screen.getByText(note)).toBeVisible();
    expect(screen.queryByRole("button", { name: "Detach mp0" })).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Move mp0 to another storage" }),
    ).toBeNull();
    const edit = screen.queryByRole("button", { name: "Edit mp0" });
    expect(edit !== null).toBe(opens);
    if (edit) {
      await user.click(edit);
      expect(
        screen.getByRole("checkbox", { name: "Read-only" }),
      ).toBeDisabled();
    }
  });
});

describe("ContainerResourcesPanel live addresses", () => {
  const eth0: GuestNetworkInterface = {
    name: "eth0",
    "hardware-address": "02:00:00:00:00:01",
    "ip-addresses": [
      { "ip-address": "192.0.2.10", "ip-address-type": "ipv4", prefix: 24 },
      { "ip-address": "2001:db8::10", "ip-address-type": "ipv6", prefix: 64 },
    ],
  };

  // Matched to its NIC by MAC, as Proxmox's Network tab does: the configured
  // address as it is, any other (DHCP, SLAAC) marked dynamic.
  it.each([
    [
      "lists the addresses a running NIC has",
      { data: [eth0], isError: false, error: null },
      ["192.0.2.10/24", "2001:db8::10/64 (dynamic)"],
    ],
    [
      "says why it could not read them",
      { data: undefined, isError: true, error: new Error("not implemented") },
      ["Could not read the addresses: not implemented"],
    ],
  ])("%s", (_name, interfaces, texts) => {
    state.interfaces = interfaces;
    state.config = {
      hostname: "linux01",
      memory: 1024,
      rootfs: "store01:vm-9991-disk-0,size=8G",
      net0: "name=eth0,bridge=vmbr0,hwaddr=02:00:00:00:00:01,ip=192.0.2.10/24,ip6=auto,type=veth",
    };
    renderWithProviders(
      <ContainerResourcesPanel {...defaultProps} ctStatus="running" />,
    );
    for (const text of texts) expect(screen.getByText(text)).toBeVisible();
  });
});

describe("ContainerResourcesPanel unused volumes", () => {
  beforeEach(() => {
    state.saved = undefined;
    state.config = {
      hostname: "ct200",
      cores: 2,
      memory: 1024,
      rootfs: "ceph:vm-200-disk-0,size=8G",
      net0: "name=eth0,bridge=vmbr0,hwaddr=BC:24:11:00:00:01,ip=dhcp,type=veth",
      // What a move-volume without "delete source" leaves behind.
      unused0: "local-lvm:vm-200-disk-0",
    };
  });

  it("lists the volume a non-deleting move left behind", () => {
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    expect(screen.getByText("unused0")).toBeInTheDocument();
    expect(screen.getByText("local-lvm:vm-200-disk-0")).toBeInTheDocument();
    expect(screen.getByText("Unused")).toBeInTheDocument();
  });

  // Saving a removal, and the confirmation that comes first, are tested in
  // ContainerResourcesPanel.volume-delete.test.tsx against the request itself.

  it("undoes a pending removal", async () => {
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    await user.click(screen.getByTitle("Remove volume"));
    await user.click(screen.getByRole("button", { name: "Undo" }));
    expect(screen.queryByText("Marked for removal")).not.toBeInTheDocument();
    expect(screen.getByTitle("Remove volume")).toBeInTheDocument();
  });

  it("lists no unused volume when there is nothing unused", () => {
    state.config = {
      hostname: "ct200",
      rootfs: "ceph:vm-200-disk-0,size=8G",
    };
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    expect(screen.queryByText("Unused")).not.toBeInTheDocument();
  });
});

describe("ContainerResourcesPanel change tracking", () => {
  beforeEach(() => {
    state.saved = undefined;
    state.config = {
      hostname: "ct200",
      cores: 2,
      memory: 1024,
      rootfs: "ceph:vm-200-disk-0,size=8G",
      // type=veth is on every Proxmox container NIC and the form has no field
      // for it; if the rebuild drops it the panel is dirty before you touch it.
      net0: "name=eth0,bridge=vmbr0,hwaddr=BC:24:11:00:00:01,ip=dhcp,type=veth",
    };
  });

  it("reports no pending changes on an untouched container", () => {
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    expect(screen.queryByText(/\d+ changes?/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /save/i })).toBeDisabled();
  });

  // Proxmox stores features as sent, in any order and with keys the form has
  // no field for. Rebuilt from its five fields, such a value opened the panel
  // dirty and lost force_rw_sys, so every Save sent a feature change that
  // Proxmox lets only root@pam make. Nesting is the one a token may change.
  it("opens clean on features with a key it has no field for, and keeps it when Nesting is ticked", async () => {
    state.config = {
      ...state.config,
      features: "keyctl=1,force_rw_sys=1",
      unprivileged: 1,
    };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    const save = screen.getByRole("button", { name: /save/i });
    expect(save).toBeDisabled();

    const nesting = screen
      .getByText("Nesting")
      .parentElement?.querySelector("button");
    if (!nesting) throw new Error("Nesting checkbox not found");
    await user.click(nesting);
    await user.click(save);

    expect(state.saved?.["fields"]).toEqual({
      features: "keyctl=1,force_rw_sys=1,nesting=1",
    });
  });

  // Proxmox refuses an empty value for most of these, and the whole write with
  // it, and stores an empty features value as sent; absent, each reads as
  // unset, so a field cleared is deleted. And pve-startup-order takes the
  // order bare: read as a key, it opened the panel dirty and went from any
  // Save.
  it.each([
    [
      "keeps a bare startup order when a delay is edited",
      { startup: "1,up=30" },
      "Up delay (s)",
      "45",
      { startup: "1,up=45" },
    ],
    [
      "deletes a startup cleared",
      { startup: "1" },
      "Startup order",
      "",
      { delete: "startup" },
    ],
    [
      "deletes a CPU limit, the other numbers and the hostname cleared",
      { cpulimit: 2, cpuunits: 200, swap: 512 },
      ["Cores", "CPU limit", "CPU units", "Swap (MiB)", "Hostname"],
      "",
      { delete: "cores,cpulimit,cpuunits,swap,hostname" },
    ],
    [
      "deletes a nameserver, search domain and tags cleared",
      { nameserver: "192.0.2.53", searchdomain: "example.com", tags: "web" },
      ["Nameserver", "Search domain", "Tags"],
      "",
      { delete: "nameserver,searchdomain,tags" },
    ],
    [
      "deletes features once the last flag is unticked",
      { features: "nesting=1", unprivileged: 1 },
      "Nesting",
      "",
      { delete: "features" },
    ],
  ])("%s", async (_name, stored, labels, value, want) => {
    state.config = { ...state.config, ...stored };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    const save = screen.getByRole("button", { name: /save/i });
    expect(save).toBeDisabled();

    for (const label of [labels].flat()) {
      if (label === "Tags") {
        // The tag editor clears through its chips' remove buttons.
        for (const chip of screen.getAllByRole("button", {
          name: /^Remove tag /,
        })) {
          await user.click(chip);
        }
        continue;
      }
      const field = screen
        .getByText(label)
        .parentElement?.querySelector("input, button");
      if (!field) throw new Error(`${label} field not found`);
      if (field instanceof HTMLButtonElement) {
        await user.click(field);
      } else {
        await user.clear(field);
        if (value) await user.type(field, value);
      }
    }
    await user.click(save);

    expect(state.saved?.["fields"]).toEqual(want);
  });

  // Unset, cores and the CPU weight have no number to show and swap is 0, as
  // Proxmox runs them; memory, which it can neither take empty nor delete,
  // holds a Save until it has a value.
  it("shows unset cores, CPU units and swap as Proxmox runs them, and holds Save while memory is cleared", async () => {
    delete state.config["cores"];
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    const input = (label: string) => {
      const el = screen.getByText(label).parentElement?.querySelector("input");
      if (!el) throw new Error(`${label} input not found`);
      return el;
    };
    expect(input("Cores")).toHaveValue(null);
    expect(input("CPU units")).toHaveValue(null);
    expect(input("Swap (MiB)")).toHaveValue(0);
    const save = screen.getByRole("button", { name: /save/i });
    expect(save).toBeDisabled();

    await user.clear(input("Memory (MiB)"));

    expect(
      screen.getByText(/cannot unset a container's memory/),
    ).toBeInTheDocument();
    // And beside the held Save itself, which may be a screen from the field.
    expect(
      within(screen.getByRole("group", { name: "Changes" })).getByText(
        /Memory is empty, so Save is held/,
      ),
    ).toBeInTheDocument();
    expect(save).toBeDisabled();
  });

  // check_ct_modify_config_perm lets only root@pam change a privileged
  // container's features, or any but nesting on an unprivileged one, and a
  // token never is root@pam.
  it.each([
    ["an unprivileged", 1, true, /only root@pam change FUSE/],
    ["a privileged", 0, false, /privileged container/],
  ])(
    "locks the features a token cannot change on %s container",
    (_name, unprivileged, nestingOpen, note) => {
      state.config = { ...state.config, features: "nesting=1", unprivileged };
      renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);

      for (const name of ["FUSE", "Keyctl", "Mknod"]) {
        expect(screen.getByRole("checkbox", { name })).toBeDisabled();
      }
      expect(screen.getByLabelText("Allowed mount types")).toBeDisabled();
      expect(screen.getByRole("checkbox", { name: "Nesting" })).toHaveProperty(
        "disabled",
        !nestingOpen,
      );
      expect(screen.getByText(note)).toBeInTheDocument();
    },
  );

  // Proxmox refuses a write whose digest is not the file's (assert_if_modified).
  // A Save carries the one its fields were read from; the Save after it, built
  // on what that one sent, has none to carry rather than a stale one.
  it("sends the digest of the config a Save was built on, and none on the next", async () => {
    const digest = "0123456789abcdef0123456789abcdef01234567";
    state.config = { ...state.config, digest };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    const save = screen.getByRole("button", { name: /save/i });

    fill(screen.getByRole("spinbutton", { name: "Cores" }), "4");
    await user.click(save);
    expect(state.saved?.["fields"]).toEqual({ cores: "4", digest });

    await waitFor(() => {
      expect(save).toBeDisabled();
    });
    fill(screen.getByRole("spinbutton", { name: "Memory (MiB)" }), "2048");
    await user.click(save);
    expect(state.saved?.["fields"]).toEqual({ memory: "2048" });
  });

  it("says to reload when Proxmox refuses a Save for a changed configuration", () => {
    state.saveError = new Error(
      "detected modified configuration - file changed by other user? Try again.",
    );
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    expect(
      within(screen.getByRole("group", { name: "Changes" })).getByText(
        /Try again\. Reload and save again\.$/,
      ),
    ).toBeVisible();
  });

  // Within the NIC string, in place: hwaddr replaced, link_down=1 appended.
  it("sends a MAC address typed in, and Disconnect, within the NIC", async () => {
    state.config = {
      ...state.config,
      net0: "name=eth0,bridge=vmbr0,hwaddr=02:00:00:00:00:01,ip=dhcp,type=veth",
    };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    await user.click(screen.getByRole("button", { name: "Edit net0" }));
    fill(
      screen.getByRole("textbox", { name: "MAC address" }),
      "02:00:00:00:00:92",
    );
    await user.click(screen.getByRole("checkbox", { name: "Disconnect" }));
    await user.click(screen.getByRole("button", { name: /save/i }));
    expect(state.saved?.["fields"]).toEqual({
      net0: "name=eth0,bridge=vmbr0,hwaddr=02:00:00:00:00:92,ip=dhcp,type=veth,link_down=1",
    });
  });

  it("keeps unmodelled NIC keys when saving an unrelated edit", async () => {
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    // The panel's labels aren't tied to their inputs, so reach the field
    // through its label's container.
    const cores = screen
      .getByText("Cores")
      .parentElement?.querySelector("input");
    if (!cores) throw new Error("Cores input not found");
    await user.clear(cores);
    await user.type(cores, "4");
    await user.click(screen.getByRole("button", { name: /save/i }));

    const fields = state.saved?.["fields"] as
      Record<string, string> | undefined;
    expect(fields?.["cores"]).toBe("4");
    // Only the edited field travels — the NIC is untouched, so it is not resent.
    expect(fields).not.toHaveProperty("net0");
  });

  // Refused for a configuration that changed, a Save is built on the old copy,
  // and nothing refetches it on a failure: Reload does.
  it("reloads the configuration once Proxmox refuses a Save for it", async () => {
    state.saveError = new Error(
      "detected modified configuration - file changed by other user? Try again.",
    );
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    state.config = { ...state.config, memory: 2048 };
    await user.click(screen.getByRole("button", { name: "Reload" }));
    await waitFor(() => {
      expect(
        screen.getByRole("spinbutton", { name: "Memory (MiB)" }),
      ).toHaveValue(2048);
    });
    expect(screen.queryByText(/Reload and save again/)).toBeNull();
  });

  // The config read again after a resize task repopulates the tab, which
  // would drop what is staged.
  it("holds a resize while other changes are staged", async () => {
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    fill(screen.getByRole("spinbutton", { name: "Cores" }), "4");
    await user.click(screen.getByRole("button", { name: "Edit rootfs" }));
    fill(screen.getByRole("textbox", { name: "Resize to" }), "16G");
    expect(screen.getByRole("button", { name: "Resize" })).toBeDisabled();
    expect(
      screen.getByText("Save the other changes first, or undo them."),
    ).toBeVisible();
  });

  // MPEdit.js resets a quota box it disables, which drops a quota set some
  // other way from the mount point its editor saves, and from no other.
  it.each([
    [
      "drops the quota of an unprivileged container's mount point edited",
      {
        unprivileged: 1,
        mp0: "store01:vm-9991-disk-1,mp=/data,quota=1,size=8G",
      },
      "Read-only",
      { mp0: "store01:vm-9991-disk-1,mp=/data,size=8G,ro=1" },
    ],
    [
      "leaves a ZFS root disk's quota alone on a Save that does not touch it",
      { rootfs: "store02:subvol-9991-disk-0,quota=1,size=8G" },
      "Cores",
      { cores: "4" },
    ],
  ])("%s", async (_name, stored, change, want) => {
    state.config = { ...state.config, ...stored };
    state.storage = [
      makeStorage({ storage: "store02", type: "zfspool", content: "rootdir" }),
    ];
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    if (change === "Cores") {
      fill(screen.getByRole("spinbutton", { name: "Cores" }), "4");
    } else {
      await user.click(screen.getByRole("button", { name: "Edit mp0" }));
      await user.click(screen.getByRole("checkbox", { name: change }));
    }
    await user.click(screen.getByRole("button", { name: /save/i }));
    expect(state.saved?.["fields"]).toEqual(want);
  });
});

describe("ContainerResourcesPanel options", () => {
  type User = ReturnType<typeof userEvent.setup>;

  beforeEach(() => {
    state.saved = undefined;
    state.config = {
      hostname: "linux01",
      memory: 1024,
      rootfs: "store01:vm-9991-disk-0,size=8G",
    };
  });

  // As Proxmox's Options editors send them (lxc/Options.js): /dev/console
  // unticked writes 0, and an emptied TTY count, Console mode at Default or an
  // emptied entrypoint deletes the key, which pve-container refuses empty.
  it.each([
    [
      "writes 0 for /dev/console unticked",
      {},
      async (user: User) => {
        await user.click(
          screen.getByRole("checkbox", { name: "/dev/console" }),
        );
      },
      { console: "0" },
    ],
    [
      "deletes a TTY count emptied",
      { tty: 4 },
      async (user: User) => {
        await user.clear(screen.getByRole("spinbutton", { name: "TTY count" }));
      },
      { delete: "tty" },
    ],
    [
      "deletes Console mode set to Default",
      { cmode: "shell" },
      async (user: User) => {
        await user.selectOptions(
          screen.getByRole("combobox", { name: "Console mode" }),
          "Default (tty)",
        );
      },
      { delete: "cmode" },
    ],
    [
      "deletes an entrypoint emptied",
      { entrypoint: "/usr/local/bin/app01" },
      async (user: User) => {
        await user.clear(screen.getByRole("textbox", { name: "Entrypoint" }));
      },
      { delete: "entrypoint" },
    ],
  ])("%s", async (_name, stored, change, want) => {
    state.config = { ...state.config, ...stored };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    await change(user);
    await user.click(screen.getByRole("button", { name: /save/i }));
    expect(state.saved?.["fields"]).toEqual(want);
  });

  // Shown with no editor, as Proxmox's Options and Resources show them: only
  // root@pam may set a hookscript or a device; the entrypoint needs pve-manager
  // 9.0.16 on the node.
  it("shows the OS, architecture, hookscript and devices read-only, and no entrypoint on an older node", () => {
    state.nodes = [
      { name: "pve-01", pve_version: "pve-manager/9.0.15/0123abcd" },
    ];
    state.config = {
      ...state.config,
      ostype: "debian",
      arch: "amd64",
      hookscript: "local:snippets/hookscript.pl",
      dev0: "/dev/ttyUSB0,mode=0660",
    };
    renderWithProviders(
      <ContainerResourcesPanel {...defaultProps} nodeName="pve-01" />,
    );
    for (const [name, value] of [
      ["OS type", "debian"],
      ["Architecture", "amd64"],
      ["Hookscript", "local:snippets/hookscript.pl"],
    ] as const) {
      expect(screen.getByRole("textbox", { name })).toHaveValue(value);
    }
    expect(
      within(deviceRow("dev0")).getByText("/dev/ttyUSB0,mode=0660"),
    ).toBeVisible();
    expect(screen.queryByRole("textbox", { name: "Entrypoint" })).toBeNull();
  });
});

describe("ContainerResourcesPanel environment", () => {
  beforeEach(() => {
    state.saved = undefined;
    state.config = {
      hostname: "linux01",
      memory: 1024,
      rootfs: "store01:vm-9991-disk-0,size=8G",
      env: "HZ=1",
    };
  });

  /** The last of the rows' fields named `name`: a row just added. */
  function lastField(name: string): HTMLElement {
    const field = screen.getAllByRole("textbox", { name }).at(-1);
    if (!field) throw new Error(`no ${name} field`);
    return field;
  }

  // As EnvEdit.js sends it: the variables NUL-joined, delete=env once none
  // is left.
  it.each([
    [
      "sends a variable added, NUL-joined",
      async (user: ReturnType<typeof userEvent.setup>) => {
        await user.click(screen.getByRole("button", { name: "Add variable" }));
        fill(lastField("Variable name"), "HZ2");
        fill(lastField("Variable value"), "a b");
      },
      { env: "HZ=1\0HZ2=a b" },
    ],
    [
      "deletes the environment once its last variable is removed",
      async (user: ReturnType<typeof userEvent.setup>) => {
        await user.click(
          screen.getByRole("button", { name: "Remove variable" }),
        );
      },
      { delete: "env" },
    ],
    // pve-container's env pattern takes word characters only in a name.
    [
      "holds Save for a name Proxmox refuses",
      async (user: ReturnType<typeof userEvent.setup>) => {
        await user.clear(lastField("Variable name"));
        await user.type(lastField("Variable name"), "HZ 1");
      },
      undefined,
    ],
  ])("%s", async (_name, change, want) => {
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    await change(user);
    await user.click(screen.getByRole("button", { name: /save/i }));
    expect(state.saved?.["fields"]).toEqual(want);
  });

  // The config read masks env for a caller who may not read it
  // (GetContainerConfig): Hidden, no editor, and never sent back.
  it("shows a masked environment as Hidden and sends nothing for it", async () => {
    state.config = { ...state.config, env: "**********" };
    const user = userEvent.setup();
    renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);
    expect(screen.getByText("Hidden")).toBeVisible();
    expect(screen.queryByRole("textbox", { name: "Variable name" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Add variable" })).toBeNull();
    fill(screen.getByRole("spinbutton", { name: "Cores" }), "4");
    await user.click(screen.getByRole("button", { name: /save/i }));
    expect(state.saved?.["fields"]).toEqual({ cores: "4" });
  });
});

// Proxmox queues a change it cannot make on a running container; the config
// read shows it applied, so the panel marks it. Revert is per key, as
// Proxmox's: it sends that key and the digest, nothing else, asking first only
// while edits are unsaved.
it("marks queued changes and reverts one key with the config's digest", async () => {
  state.config = {
    hostname: "linux01",
    memory: 1024,
    tty: 3,
    cmode: "console",
    digest: "d1",
  };
  state.pending = [
    { key: "tty", value: "2", pending: "3" },
    { key: "cmode", value: "tty", pending: "console" },
  ];
  state.saved = undefined;
  renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);

  expect(screen.getByText(/tty: 2 → 3/)).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Revert tty" }));
  await waitFor(() => {
    expect(state.saved).toEqual({
      clusterId: "c1",
      ctId: "ct-1",
      keys: ["tty"],
      digest: "d1",
    });
  });
});

// A stale digest is refused again however often Revert is pressed: the config
// read stays fresh, so the panel offers Reload, which reads it again.
it("answers a stale Revert with Reload, which reads the config again", async () => {
  state.config = { hostname: "linux01", memory: 1024, tty: 3, digest: "d1" };
  state.pending = [{ key: "tty", value: "2", pending: "3" }];
  state.revertError = new Error(
    "detected modified configuration - file changed by other user? Try again.",
  );
  renderWithProviders(<ContainerResourcesPanel {...defaultProps} />);

  expect(screen.getByRole("alert")).toHaveTextContent(/Reload and save again/);
  const before = state.configReads;
  await userEvent.click(screen.getByRole("button", { name: "Reload" }));
  await waitFor(() => {
    expect(state.configReads).toBeGreaterThan(before);
  });
});
