import { afterEach, expect, it, vi } from "vitest";
import { act, screen, waitFor, within } from "@testing-library/react";
import { toast } from "sonner";
import { renderWithProviders } from "@/test/test-utils";
import { deferred } from "@/test/fake-server";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { fill, setupUser } from "@/test/user";
import {
  DirectorySection,
  LVMSection,
  LVMThinSection,
  ZFSPoolsSection,
} from "./NodeStorageSections";

const NODE = "/api/v1/clusters/c1/nodes/pve-01";
// What the create pickers read, as Proxmox's do.
const UNUSED = `${NODE}/disks/list?type=unused&include-partitions=1&skipsmart=1`;
const DISK = {
  model: "",
  serial: "",
  size: 1e12,
  disk_type: "ssd",
  health: "PASSED",
  wearout: "",
  gpt: 1,
  used: "",
};

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

afterEach(() => {
  vi.unstubAllGlobals();
});

// Create ZFS sends what Proxmox's dialog sends: ashift 12, compression on and
// add_storage by default, draid-config with a dRAID level, and nothing for a
// name zpool reserves. Before, a pool was never added as a storage.
it.each([
  {
    name: "the defaults",
    pool: "store05",
    raid: "single",
    sent: {
      name: "store05",
      raidlevel: "single",
      devices: "/dev/sdb",
      compression: "on",
      ashift: 12,
      add_storage: true,
    },
  },
  {
    name: "a dRAID level",
    pool: "store05",
    raid: "draid",
    sent: {
      name: "store05",
      raidlevel: "draid",
      devices: "/dev/sdb",
      compression: "on",
      ashift: 12,
      "draid-config": "data=2,spares=1",
      add_storage: true,
    },
  },
  { name: "a reserved name", pool: "mirror1", raid: "single", sent: null },
])("Create ZFS with $name", async ({ pool, raid, sent }) => {
  stubApi(
    {
      [`${NODE}/disks/zfs`]: listOf([]),
      [UNUSED]: listOf([{ ...DISK, dev_path: "/dev/sdb" }]),
    },
    { [`POST ${NODE}/disks/zfs`]: { status: "ok", upid: "UPID:x" } },
  );
  const user = setupUser();
  renderWithProviders(
    <ZFSPoolsSection clusterId="c1" nodeName="pve-01" canEdit />,
  );
  await user.click(screen.getByRole("button", { name: "Create ZFS" }));
  fill(screen.getByPlaceholderText("e.g. mypool"), pool);
  fill(screen.getByDisplayValue("Single disk"), raid);
  if (raid === "draid") {
    fill(screen.getByLabelText("Data devices"), "2");
    fill(screen.getByLabelText("Spares"), "1");
  }
  await user.click(await screen.findByRole("checkbox", { name: /\/dev\/sdb/ }));

  const create = screen.getByRole("button", { name: "Create" });
  if (sent === null) {
    expect(create).toBeDisabled();
    return;
  }
  await user.click(create);
  await waitFor(() => {
    expect(bodiesOf("POST", `${NODE}/disks/zfs`)).toEqual([sent]);
  });
});

// A create changes which disks are unused, so the pickers' list is read again.
it("reads the create pickers' disks again after a create", async () => {
  const api = stubApi(
    {
      [`${NODE}/disks/zfs`]: listOf([]),
      [UNUSED]: listOf([{ ...DISK, dev_path: "/dev/sdb" }]),
    },
    { [`POST ${NODE}/disks/zfs`]: { status: "ok", upid: "UPID:x" } },
  );
  const user = setupUser();
  renderWithProviders(
    <ZFSPoolsSection clusterId="c1" nodeName="pve-01" canEdit />,
  );
  await user.click(screen.getByRole("button", { name: "Create ZFS" }));
  fill(screen.getByPlaceholderText("e.g. mypool"), "store01");
  await user.click(await screen.findByRole("checkbox", { name: /\/dev\/sdb/ }));
  await user.click(screen.getByRole("button", { name: "Create" }));
  await waitFor(() => {
    expect(api.sent.filter((r) => r === `GET ${UNUSED}`).length).toBe(2);
  });
});

// Each create picker offers an unused partition, as Proxmox's do; before, they
// listed whole disks only.
it.each([
  {
    Section: ZFSPoolsSection,
    create: "Create ZFS",
    list: "zfs",
    role: "checkbox",
  },
  { Section: LVMSection, create: "Create LVM", list: "lvm", role: "option" },
  {
    Section: LVMThinSection,
    create: "Create LVM-thin",
    list: "lvmthin",
    role: "option",
  },
  {
    Section: DirectorySection,
    create: "Create directory",
    list: "directory",
    role: "option",
  },
] as const)(
  "$create offers an unused partition",
  async ({ Section, create, list, role }) => {
    stubApi({
      [`${NODE}/disks/${list}`]: listOf([]),
      [UNUSED]: listOf([
        {
          ...DISK,
          dev_path: "/dev/sdb1",
          disk_type: "partition",
          parent: "/dev/sdb",
        },
      ]),
    });
    const user = setupUser();
    renderWithProviders(<Section clusterId="c1" nodeName="pve-01" canEdit />);
    await user.click(screen.getByRole("button", { name: create }));
    expect(
      await screen.findByRole(role, { name: /\/dev\/sdb1/ }),
    ).toBeInTheDocument();
  },
);

// The Detail button reads the pool's own route and shows Proxmox's status
// window: health, scan, the action to take, and the tree with its counters.
it("shows a pool's Detail from its own route, read-only", async () => {
  stubApi({
    [`${NODE}/disks/zfs`]: listOf([
      {
        name: "store01",
        size: 1000,
        alloc: 1,
        free: 999,
        frag: 0,
        dedup: 1,
        health: "DEGRADED",
      },
    ]),
    [`${NODE}/disks/zfs/store01`]: {
      name: "store01",
      state: "DEGRADED",
      status: "A device was removed.",
      action: "Replace the device.",
      scan: "scrub repaired 0B",
      errors: "No known data errors",
      children: [
        {
          name: "mirror-0",
          state: "DEGRADED",
          read: 0,
          write: 0,
          cksum: 0,
          msg: "",
          children: [
            {
              name: "/dev/sda1",
              state: "ONLINE",
              read: 0,
              write: 0,
              cksum: 1.2,
              msg: "",
              children: null,
            },
            {
              name: "/dev/sdb1",
              state: "REMOVED",
              read: 0,
              write: 0,
              cksum: 0,
              msg: "was /dev/sdb1",
              children: null,
            },
          ],
        },
      ],
    },
  });
  const user = setupUser();
  renderWithProviders(
    <ZFSPoolsSection clusterId="c1" nodeName="pve-01" canEdit={false} />,
  );
  await user.click(
    await screen.findByRole("button", { name: "Status of store01" }),
  );
  const dialog = await screen.findByRole("dialog");
  await within(dialog).findByText("Replace the device.");
  expect(within(dialog).getByText("was /dev/sdb1")).toBeInTheDocument();
  expect(within(dialog).getByText("1.2")).toBeInTheDocument();
  expect(within(dialog).getByText("/dev/sda1")).toBeInTheDocument();
});

// A volume group lists its physical volumes under it, each with the share
// logical volumes hold, as Proxmox's LVM view (node/LVM.js); before, a count.
it("lists a volume group's physical volumes under it", async () => {
  stubApi({
    [`${NODE}/disks/lvm`]: listOf([
      {
        name: "store02",
        size: 1000,
        free: 400,
        pv_count: 2,
        lv_count: 2,
        pvs: [
          { name: "/dev/sdb", size: 600, free: 0 },
          { name: "/dev/sdc1", size: 400, free: 400 },
        ],
      },
    ]),
    [UNUSED]: listOf([]),
  });
  renderWithProviders(
    <LVMSection clusterId="c1" nodeName="pve-01" canEdit={false} />,
  );

  await screen.findByText("/dev/sdc1");
  expect(
    screen
      .getAllByRole("row")
      .slice(1)
      .map((r) =>
        within(r)
          .getAllByRole("cell")
          .slice(0, 3)
          .map((c) => c.textContent),
      ),
  ).toEqual([
    ["store02", "2", "60%"],
    ["/dev/sdb", "", "100%"],
    ["/dev/sdc1", "", "0%"],
  ]);
});

// A directory storage made here can be destroyed here, with both cleanups
// ticked as in Proxmox's dialog, which names the device Clean up disks wipes.
it("destroys a directory storage with both cleanups", async () => {
  const api = stubApi(
    {
      [`${NODE}/disks/directory`]: listOf([
        {
          path: "/mnt/pve/store05",
          device: "/dev/sdb1",
          type: "ext4",
          options: "defaults",
          unitfile: "/etc/systemd/system/mnt-pve-store05.mount",
        },
      ]),
      [UNUSED]: listOf([]),
    },
    {
      [`DELETE ${NODE}/disks/directory/store05?cleanup-disks=true&cleanup-config=true`]:
        { status: "ok", upid: "UPID:x" },
    },
  );
  const user = setupUser();
  renderWithProviders(
    <DirectorySection clusterId="c1" nodeName="pve-01" canEdit />,
  );
  await user.click(
    await screen.findByRole("button", { name: "Destroy directory store05" }),
  );
  const dialog = await screen.findByRole("alertdialog");
  expect(within(dialog).getByText(/wipes \/dev\/sdb1/)).toBeInTheDocument();
  await user.click(within(dialog).getByRole("button", { name: "Destroy" }));
  await waitFor(() => {
    expect(api.writes()).toEqual([
      `DELETE ${NODE}/disks/directory/store05?cleanup-disks=true&cleanup-config=true`,
    ]);
  });
});

const DESTROY_STORE05 = `DELETE ${NODE}/disks/directory/store05?cleanup-disks=true&cleanup-config=true`;
const umountFailed = () =>
  new Response(
    JSON.stringify({ error: "proxmox_error", message: "umount failed" }),
    { status: 502, headers: { "Content-Type": "application/json" } },
  );

/** Directory storage store05 and store06, the first answering a destroy so. */
function twoDirectories(destroyStore05: () => Response | Promise<Response>) {
  const dir = (name: string, device: string) => ({
    path: `/mnt/pve/${name}`,
    device,
    type: "ext4",
    options: "defaults",
    unitfile: `/etc/systemd/system/mnt-pve-${name}.mount`,
  });
  stubApi(
    {
      [`${NODE}/disks/directory`]: listOf([
        dir("store05", "/dev/sdb1"),
        dir("store06", "/dev/sdc1"),
      ]),
      [UNUSED]: listOf([]),
    },
    { [DESTROY_STORE05]: destroyStore05 },
  );
}

// The rows' Destroy dialogs share one mutation: the error a destroy left in one
// row's dialog is not shown in the next row's.
it("opens a row's Destroy dialog without the error another row's left", async () => {
  twoDirectories(umountFailed);
  const user = setupUser();
  renderWithProviders(
    <DirectorySection clusterId="c1" nodeName="pve-01" canEdit />,
  );
  await user.click(
    await screen.findByRole("button", { name: "Destroy directory store05" }),
  );
  const first = await screen.findByRole("alertdialog");
  await user.click(within(first).getByRole("button", { name: "Destroy" }));
  expect(await within(first).findByText(/umount failed/)).toBeInTheDocument();
  await user.click(within(first).getByRole("button", { name: "Cancel" }));

  await user.click(
    screen.getByRole("button", { name: "Destroy directory store06" }),
  );
  const next = await screen.findByRole("alertdialog");
  expect(within(next).queryByText(/umount failed/)).toBeNull();
});

// Nor is a destroy's failure that lands after its dialog closed, with another
// row's open by then; that one waits for it, saying so, and is not "Destroying…".
it("shows a destroy's late failure in no other row's dialog", async () => {
  const held = deferred<Response>();
  twoDirectories(() => held.promise);
  const user = setupUser();
  renderWithProviders(
    <DirectorySection clusterId="c1" nodeName="pve-01" canEdit />,
  );
  await user.click(
    await screen.findByRole("button", { name: "Destroy directory store05" }),
  );
  const first = await screen.findByRole("alertdialog");
  await user.click(within(first).getByRole("button", { name: "Destroy" }));
  await user.click(within(first).getByRole("button", { name: "Cancel" }));
  await user.click(
    screen.getByRole("button", { name: "Destroy directory store06" }),
  );
  const next = await screen.findByRole("alertdialog");
  expect(within(next).getByRole("button", { name: "Destroy" })).toBeDisabled();
  expect(
    within(next).getByText("Waiting for the destroy of store05 to end."),
  ).toBeInTheDocument();

  held.resolve(umountFailed());
  // Enabled again once the other row's destroy has failed.
  await waitFor(() => {
    expect(within(next).getByRole("button", { name: "Destroy" })).toBeEnabled();
  });
  expect(within(next).queryByText(/umount failed/)).toBeNull();
});

const destroyed = () =>
  new Response(JSON.stringify({ status: "ok", upid: "UPID:x" }), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });

// One that ends after its dialog was closed, that row's dialog open again by
// then: a failure is told once, by the toast; a success closes the dialog.
it.each([
  ["fails", umountFailed],
  ["goes through", destroyed],
])(
  "a destroy that %s after its dialog was reopened is told once",
  async (outcome, answer) => {
    vi.mocked(toast.error).mockClear();
    const held = deferred<Response>();
    twoDirectories(() => held.promise);
    const user = setupUser();
    renderWithProviders(
      <DirectorySection clusterId="c1" nodeName="pve-01" canEdit />,
    );
    const openStore05 = async () => {
      await user.click(
        await screen.findByRole("button", {
          name: "Destroy directory store05",
        }),
      );
      return screen.findByRole("alertdialog");
    };
    const first = await openStore05();
    await user.click(within(first).getByRole("button", { name: "Destroy" }));
    await user.click(within(first).getByRole("button", { name: "Cancel" }));
    const again = await openStore05();
    expect(
      within(again).getByRole("button", { name: "Destroying…" }),
    ).toBeDisabled();

    held.resolve(answer());
    if (outcome === "fails") {
      await waitFor(() => {
        expect(toast.error).toHaveBeenCalledTimes(1);
      });
      expect(within(again).queryByText(/umount failed/)).toBeNull();
    } else {
      await waitFor(() => {
        expect(screen.queryByRole("alertdialog")).toBeNull();
      });
    }
  },
);

// A row gone with its dialog open (destroyed elsewhere) forgets the dialog: made
// again, the row does not open it by itself.
it("does not reopen a gone row's Destroy dialog when the row is back", async () => {
  twoDirectories(umountFailed);
  const user = setupUser();
  const { queryClient } = renderWithProviders(
    <DirectorySection clusterId="c1" nodeName="pve-01" canEdit />,
  );
  await user.click(
    await screen.findByRole("button", { name: "Destroy directory store05" }),
  );
  await screen.findByRole("alertdialog");
  const key = ["clusters", "c1", "nodes", "pve-01", "disks", "directory"];
  const listed = queryClient.getQueryData<unknown[]>(key) ?? [];

  act(() => {
    queryClient.setQueryData(key, listed.slice(1));
  });
  await waitFor(() => {
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });
  act(() => {
    queryClient.setQueryData(key, listed);
  });
  await screen.findByRole("button", { name: "Destroy directory store05" });
  expect(screen.queryByRole("alertdialog")).toBeNull();
});

// Sent again, a destroy clears the failure the last one left, and one that goes
// through closes its dialog rather than offer Destroy again.
it("clears a failure when sent again, and closes once a destroy goes through", async () => {
  const held = deferred<Response>();
  let sent = 0;
  twoDirectories(() => {
    sent += 1;
    return sent === 1 ? umountFailed() : held.promise;
  });
  const user = setupUser();
  renderWithProviders(
    <DirectorySection clusterId="c1" nodeName="pve-01" canEdit />,
  );
  await user.click(
    await screen.findByRole("button", { name: "Destroy directory store05" }),
  );
  const dialog = await screen.findByRole("alertdialog");
  await user.click(within(dialog).getByRole("button", { name: "Destroy" }));
  expect(await within(dialog).findByText(/umount failed/)).toBeInTheDocument();

  await user.click(within(dialog).getByRole("button", { name: "Destroy" }));
  expect(within(dialog).queryByText(/umount failed/)).toBeNull();
  held.resolve(destroyed());
  await waitFor(() => {
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });
});
