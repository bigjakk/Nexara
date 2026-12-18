import { describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { makeVM } from "@/test/cluster.fixtures";
import { makeStorage } from "@/test/storage.fixtures";
import type { StorageResponse } from "@/types/api";
import type { StorageContentItem } from "@/features/storage/types/storage";
import { useAuthStore } from "@/stores/auth-store";
import { NEW_GUEST_LOOK_MS } from "../api/folder-queries";
import { CreateCTDialog } from "./CreateCTDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const NODE = {
  id: "node-01",
  cluster_id: "cluster01",
  name: "pve-01",
  status: "online",
  cpu_count: 8,
  mem_total: 8589934592,
};

// A store of pve-01's own (node-01) that holds container disks.
const ROOTDIR = makeStorage({
  id: "st-01",
  cluster_id: "cluster01",
  node_id: "node-01",
  storage: "store01",
  type: "lvmthin",
  content: "rootdir,images",
});

/**
 * Answers the dialog's reads: `nodes`, `storage` for the stores, and
 * `content` by store row id for a store's template list.
 */
function serve(
  storage: StorageResponse[] = [ROOTDIR],
  nodes = [NODE],
  content: Record<string, StorageContentItem[]> = {},
) {
  const answer = (path: unknown) => {
    const p = String(path);
    const row = /\/storage\/([^/]+)\/content$/.exec(p)?.[1];
    return Promise.resolve(
      row !== undefined
        ? (content[row] ?? [])
        : p.endsWith("/nodes")
          ? nodes
          : p.endsWith("/storage")
            ? storage
            : [],
    );
  };
  vi.mocked(apiClient.list).mockImplementation(answer);
  vi.mocked(apiClient.get).mockImplementation(answer);
}

/** Opens the dialog with General filled in and a template typed. */
async function openWithTemplate(
  onOpenChange: (open: boolean) => void = () => undefined,
  folder: { id: string; name: string } | null = null,
) {
  const user = userEvent.setup();
  renderWithProviders(
    <CreateCTDialog
      open
      onOpenChange={onOpenChange}
      clusterId="cluster01"
      folder={folder}
    />,
  );
  await waitFor(() => {
    expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();
  });
  await user.click(screen.getByRole("button", { name: "Template" }));
  await user.type(
    screen.getByLabelText("Template path"),
    "local:vztmpl/debian-12.tar.zst",
  );
  return user;
}

describe("CreateCTDialog", () => {
  // The step list is a second way forward. It must not get past a step that
  // Next would hold: a container cannot be reviewed, or created, with no template.
  it("lets the step list go no further than Next would", async () => {
    serve();
    const user = userEvent.setup();
    renderWithProviders(
      <CreateCTDialog
        open
        onOpenChange={() => undefined}
        clusterId="cluster01"
      />,
    );

    // General fills itself in: the next free VMID and the only node.
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();
    });
    expect(screen.getByRole("button", { name: "Root disk" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Review" })).toBeDisabled();

    await user.click(screen.getByRole("button", { name: "Template" }));
    expect(screen.getByRole("button", { name: "Root disk" })).toBeDisabled();
    await user.type(
      screen.getByLabelText("Template path"),
      "local:vztmpl/debian-12.tar.zst",
    );

    // Every later step is valid as it opens, so the list now reaches the end.
    await user.click(screen.getByRole("button", { name: "Review" }));
    expect(
      screen.getByRole("button", { name: "Create container" }),
    ).toBeEnabled();
  });

  // The server refuses a create's start without execute:container (403), so
  // the tick is offered only to a holder, and says why to anyone else.
  it.each([
    [["manage:container"], false],
    [["manage:container", "execute:container"], true],
  ])(
    "with %j offers Start after creation: %s",
    async (permissions, offered) => {
      useAuthStore.setState({ permissions });
      serve();
      const user = await openWithTemplate();
      await user.click(screen.getByRole("button", { name: "DNS and options" }));

      const tick = screen.getByRole("checkbox", {
        name: "Start after creation",
      });
      if (offered) expect(tick).toBeEnabled();
      else expect(tick).toBeDisabled();
      expect(
        screen.queryByText(/needs the execute:container permission/) === null,
      ).toBe(offered);
    },
  );

  // A failed create closed the dialog at once, taking Proxmox's message with it.
  it("stays open on the banner when the create task fails", async () => {
    serve();
    const answer = vi.mocked(apiClient.get).getMockImplementation();
    vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
      String(path).includes("/tasks/")
        ? Promise.resolve({
            upid: "UPID:pve-01:x",
            status: "stopped",
            exit_status: "unable to create CT",
          })
        : (answer?.(path as never) ?? Promise.resolve([])),
    );
    vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:x" });
    const onOpenChange = vi.fn<(open: boolean) => void>();
    const user = await openWithTemplate(onOpenChange);
    await user.click(screen.getByRole("button", { name: "Review" }));
    await user.click(screen.getByRole("button", { name: "Create container" }));

    expect(
      await screen.findByText("Task failed: unable to create CT"),
    ).toBeInTheDocument();
    expect(onOpenChange).not.toHaveBeenCalledWith(false);
  });

  // From a folder's menu, the container is filed into the folder once its task
  // has made it: closing the dialog while the task ran used to file nothing.
  it("files the container into its folder, though closed while its task ran", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      serve();
      const read = vi.mocked(apiClient.get).getMockImplementation();
      const list = vi.mocked(apiClient.list).getMockImplementation();
      let made = false;
      vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
        String(path).includes("/tasks/")
          ? Promise.resolve(
              made
                ? { status: "stopped", exit_status: "OK" }
                : { status: "running", exit_status: "" },
            )
          : (read?.(path as never) ?? Promise.resolve([])),
      );
      // 100: the lowest free VMID, which the dialog offers when Proxmox has no
      // suggestion.
      vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
        made && String(path).endsWith("/vms")
          ? Promise.resolve([makeVM({ id: "guest-02", vmid: 100 })])
          : (list?.(path as never) ?? Promise.resolve([])),
      );
      vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:x" });
      vi.mocked(apiClient.put).mockResolvedValue(null);
      const onOpenChange = vi.fn<(open: boolean) => void>();
      const user = await openWithTemplate(onOpenChange, {
        id: "f1",
        name: "folder01",
      });
      await user.click(screen.getByRole("button", { name: "Review" }));
      await user.click(
        screen.getByRole("button", { name: "Create container" }),
      );
      await screen.findByText(/^Task running/);
      await user.click(screen.getByRole("button", { name: "Close" }));
      expect(onOpenChange).toHaveBeenCalledWith(false);

      made = true;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(NEW_GUEST_LOOK_MS);
      });
      await waitFor(() => {
        expect(apiClient.put).toHaveBeenCalledWith(
          "/api/v1/clusters/cluster01/vms/guest-02/folder",
          { folder_id: "f1" },
        );
      });
    } finally {
      vi.useRealTimers();
    }
  });

  // "Default" sent neither storage nor rootfs: Proxmox fell back to `local`,
  // which normally refuses container disks. store00 is another node's own.
  it("sends a root disk left unset on the node's first store for container disks", async () => {
    serve([
      { ...ROOTDIR, id: "st-00", storage: "store00", node_id: "node-02" },
      ROOTDIR,
    ]);
    vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:x" });
    const user = await openWithTemplate();
    await user.click(screen.getByRole("button", { name: "Review" }));
    await user.click(screen.getByRole("button", { name: "Create container" }));

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalled();
    });
    const body = vi.mocked(apiClient.post).mock.calls[0]?.[1] as {
      storage: string;
      rootfs: string;
    };
    expect(body.storage).toBe("store01");
    expect(body.rootfs).toMatch(/^store01:\d+$/);
  });

  // A node's own store has a row per node: keyed by row, store01 picked on
  // pve-01 became pve-02's first store after a node change.
  it("keeps the root disk store picked by name when the node changes", async () => {
    const node2 = { ...NODE, id: "node-02", name: "pve-02" };
    serve(
      [
        ROOTDIR,
        { ...ROOTDIR, id: "st-00", storage: "store00", node_id: "node-02" },
        { ...ROOTDIR, id: "st-02", node_id: "node-02" },
      ],
      [NODE, node2],
    );
    const user = await openWithTemplate();
    await user.click(screen.getByRole("button", { name: /^General/ }));
    await user.selectOptions(screen.getByLabelText("Node"), ["pve-01"]);
    await user.click(screen.getByRole("button", { name: /^Root disk/ }));
    await user.selectOptions(screen.getByLabelText("Storage"), ["store01"]);
    await user.click(screen.getByRole("button", { name: /^General/ }));
    await user.selectOptions(screen.getByLabelText("Node"), ["pve-02"]);
    await user.click(screen.getByRole("button", { name: /^Root disk/ }));

    expect(screen.getByLabelText<HTMLSelectElement>("Storage").value).toBe(
      "store01",
    );
  });

  // A template list is read on the node that has the store: after a node
  // change the list was still pve-01's, and its template was sent to pve-02.
  it("drops a template chosen from a store the new node lacks, and keeps a typed one", async () => {
    const node2 = { ...NODE, id: "node-02", name: "pve-02" };
    const local = makeStorage({
      cluster_id: "cluster01",
      storage: "local",
      content: "vztmpl",
    });
    const template: StorageContentItem = {
      volid: "local:vztmpl/debian-12.tar.zst",
      format: "tzst",
      size: 1,
      ctime: 1,
      content: "vztmpl",
    };
    serve(
      [
        ROOTDIR,
        { ...ROOTDIR, id: "st-02", node_id: "node-02" },
        { ...local, id: "t1", node_id: "node-01" },
        { ...local, id: "t2", node_id: "node-02" },
      ],
      [NODE, node2],
      { t1: [template] },
    );
    const user = await openWithTemplate();
    await user.clear(screen.getByLabelText("Template path"));
    await user.selectOptions(screen.getByLabelText("Template storage"), ["t1"]);
    await user.selectOptions(await screen.findByLabelText("Template"), [
      template.volid,
    ]);
    const toNode = async (name: string) => {
      await user.click(screen.getByRole("button", { name: /^General/ }));
      await user.selectOptions(screen.getByLabelText("Node"), [name]);
      await user.click(screen.getByRole("button", { name: /^Template/ }));
    };

    await toNode("pve-02");
    expect(screen.getByLabelText<HTMLInputElement>("Template path").value).toBe(
      "",
    );
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();

    await user.type(
      screen.getByLabelText("Template path"),
      "local:vztmpl/alpine.tar.zst",
    );
    // There and back: on pve-02, where the store is gone, only typing keeps it.
    await toNode("pve-01");
    await toNode("pve-02");
    expect(screen.getByLabelText<HTMLInputElement>("Template path").value).toBe(
      "local:vztmpl/alpine.tar.zst",
    );
  });

  it("holds the wizard at Root disk while no store holds container disks, and says why", async () => {
    serve([]);
    const user = await openWithTemplate();
    await user.click(screen.getByRole("button", { name: "Next" }));

    expect(
      screen.getByText(/No storage for container disks/),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
  });

  // Proxmox's wizard defaults: Nesting ticked (cleared while privileged),
  // NIC firewall on, IPv4 Static and empty, CPU units left to Proxmox.
  it.each([
    ["the defaults", false, false, "nesting=1", undefined],
    ["a privileged container", true, false, undefined, undefined],
    ["CPU units typed as 1024", false, true, "nesting=1", "1024"],
  ])(
    "creates with %s as Proxmox's wizard does",
    async (_name, privileged, units, features, cpuunits) => {
      serve();
      vi.mocked(apiClient.post).mockClear();
      vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:x" });
      const user = await openWithTemplate();
      if (privileged) {
        await user.click(screen.getByRole("button", { name: /^General/ }));
        await user.click(
          screen.getByRole("checkbox", { name: "Unprivileged container" }),
        );
        expect(
          screen.getByRole("checkbox", { name: "Nesting" }),
        ).toBeDisabled();
        await user.click(screen.getByRole("button", { name: /^Template/ }));
      }
      if (units) {
        await user.click(screen.getByRole("button", { name: /^CPU and/ }));
        await user.type(screen.getByLabelText("CPU units"), "1024");
      }
      await user.click(screen.getByRole("button", { name: "Review" }));
      await user.click(
        screen.getByRole("button", { name: "Create container" }),
      );

      await waitFor(() => {
        expect(apiClient.post).toHaveBeenCalled();
      });
      const body = vi.mocked(apiClient.post).mock.calls[0]?.[1] as {
        net0: string;
        extra?: Record<string, string>;
      };
      expect(body.net0).toBe("name=eth0,bridge=vmbr0,firewall=1");
      expect(body.extra?.["features"]).toBe(features);
      expect(body.extra?.["cpuunits"]).toBe(cpuunits);
    },
  );
  // The Root disk step's options and mount points, and the Network step's
  // Disconnect and further interfaces, reach the body as Proxmox's editors write them.
  it("sends root disk options, mount points and more interfaces", async () => {
    serve();
    vi.mocked(apiClient.post).mockClear();
    vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:x" });
    const user = await openWithTemplate();
    await user.click(screen.getByRole("button", { name: /^Root disk/ }));
    await user.selectOptions(screen.getByLabelText("ACLs"), ["1"]);
    await user.click(screen.getByRole("button", { name: "Add mount point" }));
    await user.type(screen.getByLabelText("Path"), "/data");
    await user.click(screen.getByRole("button", { name: /^Network/ }));
    await user.click(screen.getByRole("checkbox", { name: "Disconnect" }));
    await user.click(screen.getByRole("button", { name: "Add interface" }));
    await user.click(
      screen.getAllByRole("checkbox", {
        name: "Host-managed",
      })[1] as HTMLElement,
    );
    await user.click(screen.getByRole("button", { name: "Review" }));
    await user.click(screen.getByRole("button", { name: "Create container" }));

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalled();
    });
    const body = vi.mocked(apiClient.post).mock.calls[0]?.[1] as {
      rootfs: string;
      net0: string;
      extra: Record<string, string>;
    };
    expect(body.rootfs).toBe("store01:8,acl=1");
    expect(body.net0).toBe("name=eth0,bridge=vmbr0,firewall=1,link_down=1");
    expect(body.extra["mp0"]).toBe("store01:8,mp=/data,backup=1");
    expect(body.extra["net1"]).toBe(
      "name=eth1,bridge=vmbr0,firewall=1,host-managed=1",
    );
  });

  // Proxmox refuses a mount point with no path.
  it("holds Next on a mount point with no path", async () => {
    serve();
    const user = await openWithTemplate();
    await user.click(screen.getByRole("button", { name: /^Root disk/ }));
    await user.click(screen.getByRole("button", { name: "Add mount point" }));
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
  });

  // Each is a value Proxmox refuses, so Next stays held on the Network step.
  it.each([
    [
      "a bad MAC",
      async (user: ReturnType<typeof userEvent.setup>) => {
        await user.type(screen.getByLabelText("MAC address"), "zz");
      },
    ],
    [
      "Host-managed with SLAAC",
      async (user: ReturnType<typeof userEvent.setup>) => {
        await user.selectOptions(
          screen.getAllByLabelText("Mode")[1] as HTMLElement,
          ["slaac"],
        );
        await user.click(
          screen.getByRole("checkbox", { name: "Host-managed" }),
        );
      },
    ],
    [
      "a name another interface has",
      async (user: ReturnType<typeof userEvent.setup>) => {
        await user.click(screen.getByRole("button", { name: "Add interface" }));
        const name = screen.getAllByLabelText("Name")[1] as HTMLElement;
        await user.clear(name);
        await user.type(name, "eth0");
      },
    ],
  ])("holds Next on %s", async (_name, act) => {
    serve();
    const user = await openWithTemplate();
    await user.click(screen.getByRole("button", { name: /^Network/ }));
    expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();
    await act(user);
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
  });

  // Add, Add, remove net1, Add named net1 and net2 alike, and the container would not start.
  it("names a new interface for the lowest name no interface has", async () => {
    serve();
    const user = await openWithTemplate();
    await user.click(screen.getByRole("button", { name: /^Network/ }));
    await user.click(screen.getByRole("button", { name: "Add interface" }));
    await user.click(screen.getByRole("button", { name: "Add interface" }));
    await user.click(screen.getByRole("button", { name: "Remove net1" }));
    await user.click(screen.getByRole("button", { name: "Add interface" }));

    expect(
      screen.getAllByLabelText<HTMLInputElement>("Name").map((e) => e.value),
    ).toEqual(["eth0", "eth2", "eth1"]);
    expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();
  });
});
