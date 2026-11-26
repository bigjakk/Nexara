import { describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { useAuthStore } from "@/stores/auth-store";
import { makeStorage } from "@/test/storage.fixtures";
import { makeCluster, makeNode, makeVM } from "@/test/cluster.fixtures";
import { RestoreDialog } from "./RestoreDialog";
import type {
  PBSSnapshot,
  PVEBackupArchive,
  RestoreArchiveRequest,
  RestoreRequest,
} from "../types/backup";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const SNAPSHOT: PBSSnapshot = {
  id: "s1",
  pbs_server_id: "p1",
  datastore: "datastore01",
  backup_type: "vm",
  backup_id: "101",
  backup_time: 1700000000,
  size: 1024,
  verified: true,
  protected: false,
  comment: "",
  owner: "",
  last_seen_at: "",
  created_at: "",
  updated_at: "",
  ns: "",
  verify_state: "ok",
  crypt_mode: "none",
};

// Unique gives the guest new MAC addresses: off for the original guest coming
// back under its own VMID, on for a copy under a new one, and the user's own
// choice once they make one.
describe("RestoreDialog — Unique", () => {
  it("follows the VMID until the user sets it", async () => {
    vi.mocked(apiClient.list).mockResolvedValue([]);
    vi.mocked(apiClient.get).mockResolvedValue([]);
    const user = setupUser();
    renderWithProviders(<RestoreDialog snapshot={SNAPSHOT} pbsId="p1" />);
    await user.click(screen.getByRole("button", { name: "Restore" }));

    const unique = await screen.findByRole("checkbox", { name: /Unique/ });
    const vmid = screen.getByLabelText("VMID");
    expect(unique).not.toBeChecked();
    fill(vmid, "200");
    expect(unique).toBeChecked();
    await user.click(unique);
    fill(vmid, "101");
    fill(vmid, "201");
    expect(unique).not.toBeChecked();
  });
});

// The server refuses a start after restore to a caller without execute on the
// guest's kind, so the dialog does not offer the tick to one.
describe("RestoreDialog — Start after restore", () => {
  it.each([
    [["execute:vm"], true],
    [["execute:container"], false],
  ])("with %j the tick is enabled: %s", async (permissions, enabled) => {
    vi.mocked(apiClient.list).mockResolvedValue([]);
    vi.mocked(apiClient.get).mockResolvedValue([]);
    useAuthStore.setState({ permissions });
    try {
      const user = setupUser();
      renderWithProviders(<RestoreDialog snapshot={SNAPSHOT} pbsId="p1" />);
      await user.click(screen.getByRole("button", { name: "Restore" }));
      const start = await screen.findByRole("checkbox", {
        name: "Start after restore",
      });
      expect(start.hasAttribute("disabled")).toBe(!enabled);
      expect(
        screen.queryByText(/needs the execute:vm permission/) === null,
      ).toBe(enabled);
    } finally {
      useAuthStore.setState({ permissions: [] });
    }
  });
});

// With no PBS storage on the cluster, how to add one is said only to a role
// that may add storage (manage:storage).
describe("RestoreDialog — no PBS storage", () => {
  it.each([
    [["manage:backup"], false],
    [["manage:backup", "manage:storage"], true],
  ])("with %j it says how to add one: %s", async (permissions, advised) => {
    // One cluster, whose storage list has been read and holds no PBS storage.
    vi.mocked(apiClient.list).mockImplementation((path: string) =>
      Promise.resolve(
        path === "/api/v1/clusters"
          ? [makeCluster({ id: "c1", name: "cluster01" })]
          : [],
      ),
    );
    vi.mocked(apiClient.get).mockResolvedValue([]);
    useAuthStore.setState({ permissions });
    try {
      const user = setupUser();
      renderWithProviders(<RestoreDialog snapshot={SNAPSHOT} pbsId="p1" />);
      await user.click(screen.getByRole("button", { name: "Restore" }));
      expect(
        await screen.findByText(/^No PBS storage found on this PVE cluster\./),
      ).toBeInTheDocument();
      expect(screen.queryByText(/must be added as a storage/) !== null).toBe(
        advised,
      );
    } finally {
      useAuthStore.setState({ permissions: [] });
    }
  });

  // A dialog reads the list only once it opens: until then nothing is known.
  it("says nothing while the storage list is being read", async () => {
    vi.mocked(apiClient.list).mockImplementation((path: string) =>
      path === "/api/v1/clusters"
        ? Promise.resolve([makeCluster({ id: "c1", name: "cluster01" })])
        : new Promise(() => undefined),
    );
    vi.mocked(apiClient.get).mockResolvedValue([]);
    const user = setupUser();
    renderWithProviders(<RestoreDialog snapshot={SNAPSHOT} pbsId="p1" />);
    await user.click(screen.getByRole("button", { name: "Restore" }));
    await screen.findByRole("option", { name: "cluster01" });
    expect(screen.queryByText(/No PBS storage/)).not.toBeInTheDocument();
  });
});

// The server refuses a force restore to a caller without delete on the
// archive's kind, so the dialog disables the tick and never sends force.
describe("RestoreDialog — Overwrite existing VM", () => {
  it("is disabled without delete:vm and the request carries no force", async () => {
    vi.mocked(apiClient.list).mockImplementation((path: unknown) => {
      const p = String(path);
      if (p.endsWith("/clusters"))
        return Promise.resolve([{ id: "c1", name: "cluster01" }]);
      if (p.endsWith("/nodes"))
        return Promise.resolve([
          { id: "n1", name: "pve-01", status: "online" },
        ]);
      if (p.endsWith("/storage"))
        return Promise.resolve([
          {
            storage: "store01",
            type: "pbs",
            content: "backup",
            active: true,
            enabled: true,
          },
        ]);
      return Promise.resolve([]);
    });
    vi.mocked(apiClient.post).mockResolvedValue({
      upid: "UPID:pve-01:1",
      status: "restoring",
    });
    useAuthStore.setState({
      permissions: ["manage:backup", "delete:container"],
    });
    try {
      const user = setupUser();
      renderWithProviders(<RestoreDialog snapshot={SNAPSHOT} pbsId="p1" />);
      await user.click(screen.getByRole("button", { name: "Restore" }));
      const overwrite = await screen.findByRole("checkbox", {
        name: "Overwrite existing VM",
      });
      expect(overwrite).toBeDisabled();
      expect(
        screen.getByText(/needs the delete:vm permission/),
      ).toBeInTheDocument();
      await user.click(overwrite);
      const restore = within(screen.getByRole("dialog")).getByRole("button", {
        name: "Restore",
      });
      await vi.waitFor(() => {
        expect(restore).toBeEnabled();
      });
      await user.click(restore);
      await vi.waitFor(() => {
        expect(apiClient.post).toHaveBeenCalled();
      });
      expect(vi.mocked(apiClient.post).mock.calls[0]?.[1]).toMatchObject({
        force: false,
      });
    } finally {
      useAuthStore.setState({ permissions: [] });
    }
  });
});

describe("RestoreDialog — target cluster", () => {
  const clusters = [
    makeCluster({ id: "c1", name: "cluster01" }),
    makeCluster({ id: "c2", name: "cluster02" }),
  ];
  const listClusters = (path: string) =>
    Promise.resolve(path === "/api/v1/clusters" ? clusters : []);

  // From a guest's Backups tab the first cluster was pre-selected, so a
  // guest on the second cluster restored onto the first.
  it("starts on the guest's own cluster", async () => {
    vi.mocked(apiClient.list).mockImplementation(listClusters);
    vi.mocked(apiClient.get).mockResolvedValue([]);
    const user = setupUser();
    renderWithProviders(
      <RestoreDialog snapshot={SNAPSHOT} pbsId="p1" defaultClusterId="c2" />,
    );
    await user.click(screen.getByRole("button", { name: "Restore" }));
    const select = await screen.findByLabelText("Target cluster");
    await screen.findByRole("option", { name: "cluster02" });
    expect((select as HTMLSelectElement).value).toBe("c2");
  });

  // The row is drawn before the guest's node is known, and closing cleared
  // it: either way the dialog fell back to the first online node.
  it("starts on the guest's own node once it is known, and again when reopened", async () => {
    const nodes = [
      makeNode({ id: "n1", cluster_id: "c2", name: "pve-01" }),
      makeNode({ id: "n2", cluster_id: "c2", name: "pve-02" }),
    ];
    vi.mocked(apiClient.list).mockImplementation((path: string) =>
      path === "/api/v1/clusters/c2/nodes"
        ? Promise.resolve(nodes)
        : listClusters(path),
    );
    vi.mocked(apiClient.get).mockResolvedValue([]);
    const user = setupUser();
    const dialog = (node: string) => (
      <RestoreDialog
        snapshot={SNAPSHOT}
        pbsId="p1"
        defaultClusterId="c2"
        defaultNode={node}
      />
    );
    const { rerender } = renderWithProviders(dialog(""));
    rerender(dialog("pve-02"));

    for (let open = 0; open < 2; open++) {
      await user.click(screen.getByRole("button", { name: "Restore" }));
      await screen.findByRole("option", { name: /pve-02/ });
      expect(
        screen.getByLabelText<HTMLSelectElement>("Target node").value,
      ).toBe("pve-02");
      await user.click(screen.getByRole("button", { name: "Cancel" }));
    }
  });

  it("waits for a choice when there are several and no default", async () => {
    vi.mocked(apiClient.list).mockImplementation(listClusters);
    vi.mocked(apiClient.get).mockResolvedValue([]);
    const user = setupUser();
    renderWithProviders(<RestoreDialog snapshot={SNAPSHOT} pbsId="p1" />);
    await user.click(screen.getByRole("button", { name: "Restore" }));
    const select = await screen.findByLabelText("Target cluster");
    await screen.findByRole("option", { name: "cluster02" });
    expect((select as HTMLSelectElement).value).toBe("");
  });
});

// pct restore with no storage rewrites the disks onto "local", so a container
// archive offers no Default: it preselects a storage that holds rootdir.
describe("RestoreDialog — container storage", () => {
  it("offers no Default and sends the first rootdir storage on the node", async () => {
    const store = (storage: string, content: string, node_id: string) =>
      makeStorage({ storage, node_id, type: "lvmthin", content });
    vi.mocked(apiClient.list).mockImplementation((path: string) => {
      if (path.endsWith("/clusters"))
        return Promise.resolve([makeCluster({ id: "c1", name: "cluster01" })]);
      if (path.endsWith("/nodes"))
        return Promise.resolve([
          makeNode({ id: "n1", cluster_id: "c1", name: "pve-01" }),
          makeNode({ id: "n2", cluster_id: "c1", name: "pve-02" }),
        ]);
      if (path.endsWith("/storage"))
        return Promise.resolve([
          { ...store("store01", "backup", "n1"), type: "pbs" },
          // Shared store limited to other nodes: pve-01's own row is disabled.
          { ...store("store00", "rootdir", "n2"), shared: true },
          {
            ...store("store00", "rootdir", "n1"),
            enabled: false,
            shared: true,
          },
          store("store02", "rootdir", "n2"),
          store("store03", "images", "n1"),
          store("store04", "rootdir,images", "n1"),
        ]);
      return Promise.resolve([]);
    });
    vi.mocked(apiClient.get).mockResolvedValue([]);
    vi.mocked(apiClient.post).mockClear();
    vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:1" });
    useAuthStore.setState({ permissions: ["manage:backup"] });
    try {
      const user = setupUser();
      renderWithProviders(
        <RestoreDialog
          snapshot={{ ...SNAPSHOT, backup_type: "ct" }}
          pbsId="p1"
          defaultClusterId="c1"
          defaultNode="pve-01"
        />,
      );
      await user.click(screen.getByRole("button", { name: "Restore" }));
      const select = await screen.findByLabelText("Target storage");
      expect(
        screen.queryByRole("option", { name: /Default/ }),
      ).not.toBeInTheDocument();
      await vi.waitFor(() => {
        expect((select as HTMLSelectElement).value).toBe("store04");
      });
      await user.click(
        within(screen.getByRole("dialog")).getByRole("button", {
          name: "Restore",
        }),
      );
      await vi.waitFor(() => {
        expect(apiClient.post).toHaveBeenCalled();
      });
      expect(vi.mocked(apiClient.post).mock.lastCall?.[1]).toMatchObject({
        storage: "store04",
      });
    } finally {
      useAuthStore.setState({ permissions: [] });
    }
  });
});

// An archive is restored on its own cluster, and one on a node's local storage
// on that node alone; nothing about it goes through a PBS storage.
describe("RestoreDialog — a Proxmox VE archive", () => {
  const archive = (node: string): PVEBackupArchive => ({
    cluster_id: "c1",
    storage: node ? "local" : "store01",
    node,
    storage_type: node ? "dir" : "nfs",
    volid: `${node ? "local" : "store01"}:backup/vzdump-qemu-107-2026_11_20-01_00_04.vma.zst`,
    vmid: 107,
    guest_type: "qemu",
    format: "vma.zst",
    size: 1024,
    ctime: 1795482004,
    notes: "",
    protected: false,
    verify_state: "",
    encrypted: false,
  });

  it.each([
    { kind: "local", node: "pve-02", sentTo: "pve-02", nodeFixed: true },
    { kind: "shared", node: "", sentTo: "pve-01", nodeFixed: false },
  ])(
    "a $kind archive is restored on $sentTo",
    async ({ node, sentTo, nodeFixed }) => {
      vi.mocked(apiClient.list).mockImplementation((path: string) => {
        if (path === "/api/v1/clusters")
          return Promise.resolve([
            makeCluster({ id: "c1", name: "cluster01" }),
            makeCluster({ id: "c2", name: "cluster02" }),
          ]);
        if (path === "/api/v1/clusters/c1/nodes")
          return Promise.resolve([
            makeNode({ id: "n1", cluster_id: "c1", name: "pve-01" }),
            makeNode({ id: "n2", cluster_id: "c1", name: "pve-02" }),
          ]);
        return Promise.resolve([]);
      });
      vi.mocked(apiClient.get).mockResolvedValue([]);
      vi.mocked(apiClient.post).mockClear();
      vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:1" });
      useAuthStore.setState({ permissions: ["manage:backup"] });
      try {
        const user = setupUser();
        renderWithProviders(
          <RestoreDialog archive={archive(node)} defaultNode="pve-01" />,
        );
        await user.click(screen.getByRole("button", { name: "Restore" }));
        await screen.findByRole("option", { name: /pve-02/ });
        const cluster =
          screen.getByLabelText<HTMLSelectElement>("Target cluster");
        expect([cluster.value, cluster.disabled]).toEqual(["c1", true]);
        const target = screen.getByLabelText<HTMLSelectElement>("Target node");
        expect([target.value, target.disabled]).toEqual([sentTo, nodeFixed]);
        expect(screen.queryByText(/No PBS storage/)).not.toBeInTheDocument();

        await user.click(
          within(screen.getByRole("dialog")).getByRole("button", {
            name: "Restore",
          }),
        );
        await vi.waitFor(() => {
          expect(apiClient.post).toHaveBeenCalled();
        });
        expect(vi.mocked(apiClient.post).mock.lastCall).toEqual([
          "/api/v1/clusters/c1/backup-archives/restore",
          {
            volid: archive(node).volid,
            node,
            backup_type: "vm",
            target_node: sentTo,
            vmid: 107,
            force: false,
            unique: false,
            start_after_restore: false,
          },
        ]);
      } finally {
        useAuthStore.setState({ permissions: [] });
      }
    },
  );
});

// From pve-manager 9.2.33 a restore over a guest whose uid is not the backup's
// needs Proxmox's opt-in: offered with its hint when the uids differ, sent only
// when ticked; not offered on an older node, nor with no guest at the VMID.
describe("RestoreDialog — a backup of another guest", () => {
  const backupUid = "aaaaaaaaaaaaaaaaaaaa";
  const guestUid = "bbbbbbbbbbbbbbbbbbbb";
  const ARCHIVE: PVEBackupArchive = {
    cluster_id: "c1",
    storage: "store01",
    node: "",
    storage_type: "nfs",
    volid: "store01:backup/vzdump-qemu-101-2026_11_20-01_00_04.vma.zst",
    vmid: 101,
    guest_type: "qemu",
    format: "vma.zst",
    size: 1024,
    ctime: 1795482004,
    notes: "",
    protected: false,
    verify_state: "",
    encrypted: false,
  };
  const serve = (version: string, guest: boolean, backupAnswers = true) => {
    vi.mocked(apiClient.list).mockImplementation((path: string) => {
      if (path === "/api/v1/clusters")
        return Promise.resolve([makeCluster({ id: "c1", name: "cluster01" })]);
      if (path === "/api/v1/clusters/c1/nodes")
        return Promise.resolve([
          makeNode({ id: "n1", name: "pve-01", pve_version: version }),
        ]);
      if (path === "/api/v1/clusters/c1/storage")
        return Promise.resolve([
          makeStorage({ storage: "store01", type: "pbs", content: "backup" }),
        ]);
      if (path === "/api/v1/clusters/c1/vms" && guest)
        return Promise.resolve([
          makeVM({ id: "v1", vmid: 101, name: "linux01", status: "stopped" }),
        ]);
      return Promise.resolve([]);
    });
    vi.mocked(apiClient.get).mockImplementation((path: string) => {
      if (path === "/api/v1/clusters/c1/vms/v1/config")
        return Promise.resolve({ meta: `ctime=1700000000,uid=${guestUid}` });
      if (!backupAnswers && /\/(identity|config)\?/.test(path))
        return new Promise(() => undefined);
      if (path.includes("/identity?"))
        return Promise.resolve({ uid: backupUid });
      if (path.includes("/config?"))
        return Promise.resolve({
          config: `meta: ctime=1700000000,uid=${backupUid}\nname: linux01\n`,
        });
      if (path.includes("/tasks/"))
        return Promise.resolve({
          status: "stopped",
          exit_status: `backup belongs to another guest: its uid '${backupUid}' differs from uid '${guestUid}' of the existing VM 101 - use 'allow-identity-mismatch' to overwrite the VM anyway`,
        });
      return Promise.resolve([]);
    });
    vi.mocked(apiClient.get).mockClear();
    vi.mocked(apiClient.post).mockClear();
    vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:1" });
  };
  const dialog = (source: "snapshot" | "archive") =>
    source === "snapshot" ? (
      <RestoreDialog
        snapshot={SNAPSHOT}
        pbsId="p1"
        defaultClusterId="c1"
        defaultNode="pve-01"
      />
    ) : (
      <RestoreDialog archive={ARCHIVE} defaultNode="pve-01" />
    );
  const optIn = { name: "Allow restoring a backup of another guest" };
  const newer = "pve-manager/9.3.1/1a2b3c4d";
  // Opens the dialog over guest 101 and answers its Restore button.
  const openOverwrite = async (source: "snapshot" | "archive") => {
    const user = setupUser();
    renderWithProviders(dialog(source));
    await user.click(screen.getByRole("button", { name: "Restore" }));
    await user.click(
      await screen.findByRole("checkbox", { name: "Overwrite existing VM" }),
    );
    const restore = within(screen.getByRole("dialog")).getByRole("button", {
      name: "Restore",
    });
    return { user, restore };
  };

  it.each([
    {
      why: "a PBS snapshot of another guest",
      source: "snapshot" as const,
      version: newer,
      guest: true,
      offered: true,
    },
    {
      why: "an archive of another guest",
      source: "archive" as const,
      version: newer,
      guest: true,
      offered: true,
    },
    {
      why: "onto a 9.2.32 node",
      source: "snapshot" as const,
      version: "pve-manager/9.2.32/1a2b3c4d",
      guest: true,
      offered: false,
    },
    {
      why: "with no guest at the VMID",
      source: "archive" as const,
      version: newer,
      guest: false,
      offered: false,
    },
  ])("$why: offered $offered", async ({ source, version, guest, offered }) => {
    serve(version, guest);
    useAuthStore.setState({ permissions: ["manage:backup", "delete:vm"] });
    try {
      const { user, restore } = await openOverwrite(source);
      await vi.waitFor(() => {
        expect(restore).toBeEnabled();
      });
      if (offered) {
        await user.click(await screen.findByRole("checkbox", optIn));
        expect(screen.getByText(/different Unique IDs/)).toBeInTheDocument();
      } else {
        if (guest) await screen.findByText(/^Auto-selected pve-01/);
        // The identity check's own reads; an archive's configuration is read
        // on every open, for the overrides' placeholders.
        const reads = vi.mocked(apiClient.get).mock.calls;
        expect(
          reads.filter(([p]) =>
            /\/identity\?|\/(vms|containers)\/[^/?]+\/config/.test(p),
          ),
        ).toEqual([]);
        expect(screen.queryByRole("checkbox", optIn)).not.toBeInTheDocument();
      }
      await user.click(restore);
      await vi.waitFor(() => {
        expect(apiClient.post).toHaveBeenCalled();
      });
      expect(
        (
          vi.mocked(apiClient.post).mock.lastCall?.[1] as
            RestoreRequest | RestoreArchiveRequest
        ).allow_identity_mismatch,
      ).toBe(offered ? true : undefined);
    } finally {
      useAuthStore.setState({ permissions: [] });
    }
  });

  // Proxmox masks its window while it reads the backup's configuration.
  it("keeps Restore disabled while the uids are read", async () => {
    serve(newer, true, false);
    useAuthStore.setState({ permissions: ["manage:backup", "delete:vm"] });
    try {
      const { restore } = await openOverwrite("snapshot");
      await screen.findByText(/^Auto-selected pve-01/);
      expect(restore).toBeDisabled();
      expect(screen.queryByRole("checkbox", optIn)).not.toBeInTheDocument();
    } finally {
      useAuthStore.setState({ permissions: [] });
    }
  });

  it("does not carry the tick over to another VMID", async () => {
    serve(newer, true);
    useAuthStore.setState({ permissions: ["manage:backup", "delete:vm"] });
    try {
      const { user } = await openOverwrite("archive");
      await user.click(await screen.findByRole("checkbox", optIn));
      fill(screen.getByLabelText("VMID"), "102");
      fill(screen.getByLabelText("VMID"), "101");
      expect(await screen.findByRole("checkbox", optIn)).not.toBeChecked();
    } finally {
      useAuthStore.setState({ permissions: [] });
    }
  });

  // Left unticked, the restore fails, in its task or refused before the guest
  // is stopped: the dialog says what would let it through.
  it.each([
    { why: "in its task", version: newer, refused: false, says: /tick “/ },
    { why: "before the stop", version: newer, refused: true, says: /tick “/ },
    {
      why: "on a node of unknown version",
      version: "",
      refused: false,
      says: /version is unknown/,
    },
  ])(
    "names the way through when it fails $why",
    async ({ version, refused, says }) => {
      serve(version, true);
      if (refused)
        vi.mocked(apiClient.post).mockRejectedValue(
          new ApiClientError(409, {
            error: "conflict",
            message: `The backup is of another guest: its uid ${backupUid} is not linux01's, ${guestUid}. Nothing was changed; allow_identity_mismatch overwrites it anyway.`,
          }),
        );
      useAuthStore.setState({ permissions: ["manage:backup", "delete:vm"] });
      try {
        const { user, restore } = await openOverwrite("snapshot");
        if (version) await screen.findByRole("checkbox", optIn);
        else await screen.findByText(/^Auto-selected pve-01/);
        await vi.waitFor(() => {
          expect(restore).toBeEnabled();
        });
        await user.click(restore);
        expect(await screen.findByText(says)).toBeInTheDocument();
      } finally {
        useAuthStore.setState({ permissions: [] });
      }
    },
  );
});

// Proxmox's own restore options (window/Restore.js): Live restore only for a VM
// backup on PBS, where it takes Start's place; the privilege level only for a
// container; and of the overrides only what is filled in is sent.
describe("RestoreDialog — Proxmox's restore options", () => {
  const NFS_ARCHIVE: PVEBackupArchive = {
    cluster_id: "c1",
    storage: "store01",
    node: "",
    storage_type: "nfs",
    volid: "store01:backup/vzdump-qemu-101-2026_11_20-01_00_04.vma.zst",
    vmid: 101,
    guest_type: "qemu",
    format: "vma.zst",
    size: 1024,
    ctime: 1795482004,
    notes: "",
    protected: false,
    verify_state: "",
    encrypted: false,
  };
  it.each([
    {
      source: "a VM snapshot on PBS",
      dialog: (
        <RestoreDialog
          snapshot={SNAPSHOT}
          pbsId="p1"
          defaultClusterId="c1"
          defaultNode="pve-01"
        />
      ),
      live: true,
      privilege: false,
    },
    // The server reads it through a storage of the snapshot's namespace.
    {
      source: "a VM snapshot in a PBS namespace",
      dialog: (
        <RestoreDialog
          snapshot={{ ...SNAPSHOT, ns: "ns01" }}
          pbsId="p1"
          defaultClusterId="c1"
          defaultNode="pve-01"
        />
      ),
      live: true,
      privilege: false,
      ns: "ns01",
    },
    {
      source: "a VM archive on NFS",
      dialog: <RestoreDialog archive={NFS_ARCHIVE} defaultNode="pve-01" />,
      live: false,
      privilege: false,
    },
    {
      source: "a container snapshot on PBS",
      dialog: (
        <RestoreDialog
          snapshot={{ ...SNAPSHOT, backup_type: "ct" }}
          pbsId="p1"
          defaultClusterId="c1"
          defaultNode="pve-01"
        />
      ),
      live: false,
      privilege: true,
    },
  ])(
    "$source: Live restore $live, Privilege level $privilege",
    async ({ dialog, live, privilege, ns }) => {
      vi.mocked(apiClient.list).mockImplementation((path: string) => {
        if (path === "/api/v1/clusters")
          return Promise.resolve([
            makeCluster({ id: "c1", name: "cluster01" }),
          ]);
        if (path === "/api/v1/clusters/c1/nodes")
          return Promise.resolve([
            makeNode({ id: "n1", cluster_id: "c1", name: "pve-01" }),
          ]);
        if (path === "/api/v1/clusters/c1/storage")
          return Promise.resolve([
            makeStorage({ storage: "store01", type: "pbs", content: "backup" }),
            makeStorage({ storage: "store02", content: "rootdir,images" }),
          ]);
        return Promise.resolve([]);
      });
      vi.mocked(apiClient.get).mockResolvedValue([]);
      vi.mocked(apiClient.post).mockClear();
      vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:1" });
      useAuthStore.setState({
        permissions: [
          "manage:backup",
          "execute:vm",
          "execute:container",
          "manage:vm",
          "manage:container",
        ],
      });
      try {
        const user = setupUser();
        renderWithProviders(dialog);
        await user.click(screen.getByRole("button", { name: "Restore" }));
        const start = await screen.findByRole("checkbox", {
          name: "Start after restore",
        });
        const liveBox = screen.queryByRole("checkbox", {
          name: "Live restore",
        });
        expect(liveBox !== null).toBe(live);
        expect(
          screen.queryByRole("group", { name: "Privilege level" }) !== null,
        ).toBe(privilege);
        await user.click(start);
        if (liveBox) {
          await user.click(liveBox);
          expect(start).toBeDisabled();
        }
        if (privilege) {
          await user.click(screen.getByRole("radio", { name: "Unprivileged" }));
          fill(screen.getByLabelText("Hostname"), "linux09");
        }
        const restore = within(screen.getByRole("dialog")).getByRole("button", {
          name: "Restore",
        });
        await vi.waitFor(() => {
          expect(restore).toBeEnabled();
        });
        await user.click(restore);
        await vi.waitFor(() => {
          expect(apiClient.post).toHaveBeenCalled();
        });
        const body = vi.mocked(apiClient.post).mock.lastCall?.[1] as
          RestoreRequest | RestoreArchiveRequest;
        expect(body).toMatchObject({ start_after_restore: !live });
        expect((body as RestoreRequest).ns).toBe(ns);
        expect(body.live_restore).toBe(live ? true : undefined);
        expect([body.unprivileged, body.name]).toEqual(
          privilege ? [true, "linux09"] : [undefined, undefined],
        );
        for (const blank of ["bwlimit", "memory", "cores", "sockets"])
          expect(body).not.toHaveProperty(blank);
      } finally {
        useAuthStore.setState({ permissions: [] });
      }
    },
  );
});
