import { describe, it, expect, vi, beforeEach } from "vitest";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { deferred } from "@/test/fake-server";
import { fill, setupUser } from "@/test/user";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { HardwarePanel } from "./HardwarePanel";
import { grantPermissions } from "@/test/permissions";

// The transport is mocked rather than the hooks, so the real useDetachDisk and
// useSetVMConfig run and each test can assert the exact request that leaves
// the browser — which is the claim a destructive action's test has to make.
vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// Not under test, and its injected stylesheet makes every getComputedStyle
// call (role queries, Radix Presence, user-event) match against its rules.
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const mockedGet = vi.mocked(apiClient.get);
const mockedList = vi.mocked(apiClient.list);
const mockedPost = vi.mocked(apiClient.post);
const mockedPut = vi.mocked(apiClient.put);

const CLUSTER = "c0000000-0000-4000-8000-000000000001";
const VM = "d0000000-0000-4000-8000-000000000001";
const CONFIG_URL = `/api/v1/clusters/${CLUSTER}/vms/${VM}/config`;
const DETACH_URL = `/api/v1/clusters/${CLUSTER}/vms/${VM}/disks/detach`;
const RESIZE_URL = `/api/v1/clusters/${CLUSTER}/vms/${VM}/disks/resize`;
const STORAGE_URL = `/api/v1/clusters/${CLUSTER}/storage`;
const BRIDGES_URL = `/api/v1/clusters/${CLUSTER}/nodes/pve-01/bridges`;

// The digest of every fixture config: each Save sends it back.
const DIGEST = "aabbccddeeff00112233445566778899aabbccdd";

// The live disk and the unused one sit on DIFFERENT storages, so an assertion
// naming the unused volume cannot be satisfied by the live disk's.
const UNUSED_VOLUME = "store02:vm-101-disk-1";

// A VM as a disk move without "delete source" leaves it: the moved disk, and
// the source volume parked as unused0. It has no vga line, and the panel opens
// clean without one (the "HardwarePanel dirty check" tests below pin that).
function vmConfig(): Record<string, unknown> {
  return {
    digest: DIGEST,
    cores: 2,
    memory: 2048,
    scsi0: "store01:vm-101-disk-0,size=32G",
    efidisk0: "store01:vm-101-disk-2,efitype=4m,size=4M",
    unused0: UNUSED_VOLUME,
  };
}

// The one storage the Add Disk form can offer.
const imageStorage = {
  id: "e0000000-0000-4000-8000-000000000001",
  storage: "store01",
  type: "lvmthin",
  content: "images,rootdir",
  enabled: true,
  active: true,
};

// What Proxmox reports once unused0 is deleted: the key, and its volume, gone.
function serverDropsUnused0() {
  serverConfig = Object.fromEntries(
    Object.entries(serverConfig).filter(([key]) => key !== "unused0"),
  );
  return Promise.resolve({ upid: "", status: "completed" });
}

let serverConfig: Record<string, unknown>;

// Proxmox's side of every test: the config GET answers with serverConfig,
// any other GET fails, and every list but the storage list is empty.
function serveConfig() {
  mockedGet.mockImplementation((path: string) =>
    path === CONFIG_URL
      ? Promise.resolve({ ...serverConfig })
      : Promise.reject(new Error(`unexpected GET ${path}`)),
  );
  mockedList.mockImplementation((path: string) =>
    Promise.resolve(path === STORAGE_URL ? [imageStorage] : []),
  );
}

const props = {
  clusterId: CLUSTER,
  vmId: VM,
  vmStatus: "stopped",
  nodeName: "pve-01",
};

let user: UserEvent;

/** The disk row whose key label is `key` — the element holding its buttons. */
function diskRow(key: string): HTMLElement {
  const rows = screen
    .getAllByText(key, { exact: true })
    .map((label) => label.parentElement)
    .filter(
      (row): row is HTMLElement =>
        row !== null &&
        within(row).queryByRole("button", { name: /remove/i }) !== null,
    );
  expect(rows).toHaveLength(1);
  const [row] = rows;
  if (!row) throw new Error(`no disk row for ${key}`);
  return row;
}

/** Open the editor under device `key`'s row, if it is not open already. */
function openEditor(card: HTMLElement, key: string) {
  const edit = within(card).getByRole("button", { name: `Edit ${key}` });
  if (edit.getAttribute("aria-expanded") !== "true") fireEvent.click(edit);
}

/** The card of disk `key`, opened: the element holding its Cache and Resize to. */
function diskCard(key: string): HTMLElement {
  const card = diskRow(key).parentElement;
  if (!card) throw new Error(`no disk card for ${key}`);
  openEditor(card, key);
  return card;
}

async function openDeleteDialog() {
  await user.click(
    within(diskRow("unused0")).getByRole("button", { name: /remove/i }),
  );
  return screen.findByRole("alertdialog");
}

// One change of every staged kind — a disk and a device marked for removal, a
// new disk and a new device — each through the control a user would use. They
// are the four kinds of state Save applies that a config refetch does not
// re-read, so a test of "everything staged is cleared" has to stage all four.
async function stageOneOfEachKind() {
  await user.click(
    within(diskRow("scsi0")).getByRole("button", { name: /remove/i }),
  );
  await user.click(
    within(diskRow("efidisk0")).getByRole("button", { name: /remove/i }),
  );
  await user.click(screen.getByRole("button", { name: "Add disk" }));
  const addDiskForm = screen.getByText("New hard disk").parentElement;
  if (!addDiskForm) throw new Error("Add Disk form not found");
  fill(within(addDiskForm).getByDisplayValue("Select..."), "store01");
  await user.click(within(addDiskForm).getByRole("button", { name: "Add" }));
  await user.click(screen.getByRole("button", { name: /add device/i }));
  await user.click(
    await screen.findByRole("menuitem", { name: /serial port/i }),
  );
  await user.click(
    within(await screen.findByRole("dialog")).getByRole("button", {
      name: "Add",
    }),
  );
  // Both removals say so on their rows: the disk's and the EFI disk's.
  expect(screen.getAllByText(/marked for\s+removal/i)).toHaveLength(2);
  expect(
    within(
      screen.getByText("efidisk0", { exact: true }).parentElement ??
        document.body,
    ).getByRole("button", { name: "Undo" }),
  ).toBeInTheDocument();
  expect(screen.getByText("Created on save")).toBeInTheDocument();
  expect(screen.getByText("serial0")).toBeInTheDocument();
}

function expectNothingStaged() {
  expect(screen.queryByText(/marked for\s+removal/i)).not.toBeInTheDocument();
  expect(screen.queryByText("Created on save")).not.toBeInTheDocument();
  expect(screen.queryByText("serial0")).not.toBeInTheDocument();
}

beforeEach(() => {
  user = setupUser();
  // reset, not clear: one test's post implementation must not answer the
  // next test's request.
  vi.resetAllMocks();
  serverConfig = vmConfig();
  serveConfig();
});

// The tab's edits take this; without it the tab is read-only.
beforeEach(() => {
  grantPermissions("manage:vm");
});

// A Viewer got Add device, Add disk, every field and Save, each answering 403.
// The CD/DVD drive's media shows in its summary, as there is no picker.
it("shows a role without manage:vm the hardware read-only", async () => {
  grantPermissions("view:vm");
  serverConfig = {
    ...vmConfig(),
    ide2: "store01:iso/installer.iso,media=cdrom",
  };
  renderWithProviders(<HardwarePanel {...props} />);
  await screen.findByText("unused0");

  expect(screen.getByRole("spinbutton", { name: "Cores" })).toBeDisabled();
  expect(screen.getByText("store01:iso/installer.iso")).toBeInTheDocument();
  for (const name of [/add device/i, "Add disk", "Save changes"]) {
    expect(screen.queryByRole("button", { name })).toBeNull();
  }
  // The disk and the drive: the disk's "later" would move it.
  const moves = screen.getAllByRole("button", { name: /in the boot order$/ });
  expect(moves).toHaveLength(4);
  for (const move of moves) expect(move).toBeDisabled();
});

// IDE takes no iothread; a disk added with it was refused at Save ("property
// is not defined in schema").
describe("HardwarePanel add disk", () => {
  // A thick LVM store picks the format itself (qcow2 with a volume chain on
  // Proxmox VE 9), which Add disk showed as raw.
  it("shows a thick LVM store's format as the store's own", async () => {
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === STORAGE_URL
          ? [{ ...imageStorage, storage: "store03", type: "lvm" }]
          : [],
      ),
    );
    renderWithProviders(<HardwarePanel {...props} />);
    await screen.findByText("unused0");
    await user.click(screen.getByRole("button", { name: "Add disk" }));
    const form = screen.getByText("New hard disk").parentElement;
    if (!form) throw new Error("Add Disk form not found");
    fill(within(form).getByDisplayValue("Select..."), "store03");

    expect(within(form).getByDisplayValue(/^The store's own/)).toBeDisabled();
  });

  it("sends a disk added on IDE without the IO thread it cannot take", async () => {
    mockedPut.mockResolvedValue({ status: "ok" });
    renderWithProviders(<HardwarePanel {...props} />);
    await screen.findByText("unused0");
    await user.click(screen.getByRole("button", { name: "Add disk" }));
    const form = screen.getByText("New hard disk").parentElement;
    if (!form) throw new Error("Add Disk form not found");
    fill(within(form).getByDisplayValue("Select..."), "store01");
    await user.click(within(form).getByRole("checkbox", { name: "IO thread" }));
    fill(within(form).getByDisplayValue("SCSI"), "ide");
    await user.click(within(form).getByRole("button", { name: "Add" }));
    await user.click(screen.getByText("Save changes", { selector: "button" }));

    await vi.waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    const { fields } = mockedPut.mock.calls[0]?.[1] as {
      fields: Record<string, string>;
    };
    const added = Object.entries(fields).find(([k]) => k.startsWith("ide"));
    expect(added?.[1]).toBe("store01:32");
  });
});

describe("HardwarePanel unused disk removal", () => {
  it("asks before deleting, naming the volume and saying it is permanent, sends nothing when cancelled, and still stages a live disk's removal for Save without asking", async () => {
    renderWithProviders(<HardwarePanel {...props} />);
    await screen.findByText("unused0");

    const dialog = await openDeleteDialog();

    expect(
      within(dialog).getByText("Delete unused disk unused0?"),
    ).toBeInTheDocument();
    expect(within(dialog).getByText(UNUSED_VOLUME)).toBeInTheDocument();
    expect(dialog).toHaveTextContent(/permanently delete/i);
    expect(dialog).toHaveTextContent(/from storage/i);
    expect(dialog).toHaveTextContent(/cannot be undone/i);
    // Opening the dialog is not the delete.
    expect(mockedPost).not.toHaveBeenCalled();
    expect(mockedPut).not.toHaveBeenCalled();

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));

    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(mockedPost).not.toHaveBeenCalled();
    expect(mockedPut).not.toHaveBeenCalled();
    expect(diskRow("unused0")).toBeInTheDocument();

    await user.click(
      within(diskRow("scsi0")).getByRole("button", { name: /remove/i }),
    );

    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(screen.getByText(/marked for\s+removal/i)).toBeInTheDocument();
    expect(mockedPost).not.toHaveBeenCalled();
    expect(mockedPut).not.toHaveBeenCalled();
  });

  it("sends exactly the detach request, keeps a failure on screen to retry or leave and does not carry it over, holds the dialog while the delete is in flight, and closes on success", async () => {
    const failure = new ApiClientError(409, {
      error: "conflict",
      message: "VM is locked (backup)",
    });
    const pending = deferred<unknown>();
    mockedPost
      .mockRejectedValueOnce(failure)
      .mockRejectedValueOnce(failure)
      .mockReturnValueOnce(pending.promise);
    renderWithProviders(<HardwarePanel {...props} />);
    await screen.findByText("unused0");

    let dialog = await openDeleteDialog();
    await user.click(
      within(dialog).getByRole("button", { name: "Delete disk" }),
    );

    expect(
      await within(dialog).findByText("VM is locked (backup)"),
    ).toBeInTheDocument();
    expect(mockedPost.mock.calls).toEqual([[DETACH_URL, { disk: "unused0" }]]);

    // A retry is the same request again, from the same open dialog.
    await user.click(
      within(dialog).getByRole("button", { name: "Delete disk" }),
    );
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(2);
    });
    expect(mockedPost.mock.calls[1]).toEqual([DETACH_URL, { disk: "unused0" }]);
    expect(
      await within(dialog).findByText("VM is locked (backup)"),
    ).toBeInTheDocument();

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(diskRow("unused0")).toBeInTheDocument();

    dialog = await openDeleteDialog();
    expect(
      within(dialog).queryByText("VM is locked (backup)"),
    ).not.toBeInTheDocument();

    // Once more, held in flight.
    await user.click(
      within(dialog).getByRole("button", { name: "Delete disk" }),
    );
    const confirm = await within(dialog).findByRole("button", {
      name: "Deleting...",
    });
    expect(confirm).toBeDisabled();
    // Cancel cannot un-send a request, so it is not offered as if it could.
    expect(
      within(dialog).getByRole("button", { name: "Cancel" }),
    ).toBeDisabled();
    await user.keyboard("{Escape}");
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    expect(mockedPost).toHaveBeenCalledTimes(3);

    await act(async () => {
      void serverDropsUnused0();
      pending.resolve({ upid: "", status: "completed" });
      await pending.promise;
    });
    await waitFor(() => {
      expect(dialog).not.toBeInTheDocument();
    });
    await waitFor(() => {
      expect(screen.queryByText("unused0")).not.toBeInTheDocument();
    });
    // The Remove that opened it went with its row: focus stays with the disks.
    expect(document.activeElement).toBe(diskRow("efidisk0").closest("ul"));
    expect(mockedPost.mock.calls).toEqual([
      [DETACH_URL, { disk: "unused0" }],
      [DETACH_URL, { disk: "unused0" }],
      [DETACH_URL, { disk: "unused0" }],
    ]);
    // Not smuggled into a config write alongside it.
    expect(mockedPut).not.toHaveBeenCalled();
  });

  // The delete changes the config, and the refetch re-populates every FIELD
  // from Proxmox while the STAGED changes outlive it. Before they were cleared
  // too, a memory edit vanished while a staged disk removal survived, and the
  // next Save sent the removal alone: half of what the user had prepared.
  it("discards every unsaved change after a delete, so a later Save cannot apply half of them", async () => {
    mockedPost.mockImplementation(serverDropsUnused0);
    renderWithProviders(<HardwarePanel {...props} />);
    await screen.findByText("unused0");
    const save = screen.getByText("Save changes", { selector: "button" });
    // The fixture opens clean, so Save being disabled at the end is the
    // panel having nothing to send, not the panel never having had anything.
    expect(save).toBeDisabled();

    // An unsaved field edit...
    const memory = screen
      .getByText("Memory (MiB)")
      .parentElement?.querySelector("input");
    if (!memory) throw new Error("Memory input not found");
    fill(memory, "8192");

    // ...and one change of every staged kind.
    await stageOneOfEachKind();
    expect(save).toBeEnabled();

    const dialog = await openDeleteDialog();
    expect(dialog).toHaveTextContent(
      /unsaved changes in this panel will be discarded/i,
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Delete disk" }),
    );
    await waitFor(() => {
      expect(screen.queryByText("unused0")).not.toBeInTheDocument();
    });

    // The edit is gone, re-read from Proxmox as the dialog said it would be...
    await waitFor(() => {
      expect(memory).toHaveValue(2048);
    });
    // ...and so is everything staged, which leaves Save nothing to apply.
    expectNothingStaged();
    await waitFor(() => {
      expect(save).toBeDisabled();
    });
    expect(mockedPut).not.toHaveBeenCalled();
  });

  // A disk move changes the config when its task finishes, as a change made
  // elsewhere can at any time, and every field is re-read from the new one.
  // Kept, the staged changes would go with a later Save, without the edits
  // that went with them.
  it("discards what is staged when the config changes under the panel, as a disk move's does", async () => {
    const { queryClient } = renderWithProviders(<HardwarePanel {...props} />);
    await screen.findByText("unused0");
    const save = screen.getByText("Save changes", { selector: "button" });
    await stageOneOfEachKind();
    expect(save).toBeEnabled();

    // What the move leaves: scsi0 on another storage, its source unused1.
    serverConfig = {
      ...serverConfig,
      scsi0: "store02:vm-101-disk-3,size=32G",
      unused1: "store01:vm-101-disk-0",
    };
    await act(async () => {
      await queryClient.invalidateQueries({
        queryKey: ["clusters", CLUSTER, "vms", VM, "config"],
      });
    });
    await screen.findByText("unused1");

    expectNothingStaged();
    await waitFor(() => {
      expect(save).toBeDisabled();
    });
    expect(mockedPut).not.toHaveBeenCalled();
  });

  // Save and the delete clear the staged changes through one shared list, so
  // this pins Save's use of it — for every kind, since a Save that cleared
  // only the disk removals would pass a test that staged only a disk removal.
  it("clears every staged kind once Save succeeds", async () => {
    mockedPut.mockResolvedValue({ status: "ok" });
    renderWithProviders(<HardwarePanel {...props} />);
    await screen.findByText("unused0");
    const save = screen.getByText("Save changes", { selector: "button" });
    expect(save).toBeDisabled();

    await stageOneOfEachKind();
    expect(save).toBeEnabled();
    await user.click(save);

    expect(mockedPut.mock.calls).toEqual([
      [
        CONFIG_URL,
        {
          fields: {
            digest: DIGEST,
            delete: "efidisk0,scsi0",
            scsi1: "store01:32", // thin LVM: no format, so its own raw
            serial0: "socket",
          },
        },
      ],
    ]);
    // Settled first: Save is also disabled while its own request is in
    // flight, which would satisfy the check below without anything cleared.
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
    expect(save).toBeDisabled();
    expectNothingStaged();
  });
});

// A NIC with net options the editor has no control for — queues, trunks, and
// a key newer than this code — beside ones it has, written out of print_net's
// sorted order, so a panel that rebuilt it from its fields, or re-sorted it,
// could not reproduce it.
const MAC0 = "02:00:00:00:00:01";
const NET0 = `virtio=${MAC0},bridge=vmbr0,queues=4,trunks=10;20;30,mtu=1500,rate=12.5,link_down=1,tag=5,future-opt=abc`;
// net0 as Save writes it once moveNet0ToVmbr1 has run: that segment alone
// changed.
const NET0_ON_VMBR1 = `virtio=${MAC0},bridge=vmbr1,queues=4,trunks=10;20;30,mtu=1500,rate=12.5,link_down=1,tag=5,future-opt=abc`;
// A second NIC the old builder rewrote too (firewall=on read as off, queues
// dropped), so "only the edited NIC is sent" has something to catch.
const NET1 = "e1000=02:00:00:00:00:02,bridge=vmbr2,firewall=on,queues=2";

function nicVM(extra: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    digest: DIGEST,
    cores: 2,
    memory: 2048,
    net0: NET0,
    net1: NET1,
    ...extra,
  };
}

/** The card of NIC `key`, opened: the element holding its controls. */
function nicCard(key: string): HTMLElement {
  const cards = screen
    .getAllByText(key, { exact: true })
    .map((label) => label.parentElement?.parentElement)
    .filter(
      (card): card is HTMLElement =>
        card != null &&
        within(card).queryByRole("button", { name: `Edit ${key}` }) !== null,
    );
  expect(cards).toHaveLength(1);
  const [card] = cards;
  if (!card) throw new Error(`no NIC card for ${key}`);
  openEditor(card, key);
  return card;
}

/** The input or select under the label `text`, inside `scope`. */
function control(scope: HTMLElement, text: string) {
  const el = within(scope)
    .getByText(text, { exact: true })
    .parentElement?.querySelector<HTMLInputElement | HTMLSelectElement>(
      "input, select",
    );
  if (!el) throw new Error(`no control labelled ${text}`);
  return el;
}

/** Edit net0's bridge to vmbr1, the edit NET0_ON_VMBR1 describes. */
function moveNet0ToVmbr1() {
  fill(control(nicCard("net0"), "Bridge"), "vmbr1");
}

async function renderPanel(config: Record<string, unknown>) {
  serverConfig = config;
  renderWithProviders(<HardwarePanel {...props} />);
  // The NIC cards render from the edit state the config populates, in the
  // same pass as the snapshot Save compares against. Once net0's MAC is on
  // screen, Save's state is about the config, not a panel still loading.
  await screen.findByText(MAC0);
  return screen.getByText("Save changes", { selector: "button" });
}

async function saveAndGetFields(save: HTMLElement) {
  expect(save).toBeEnabled();
  await user.click(save);
  await waitFor(() => {
    expect(mockedPut).toHaveBeenCalledTimes(1);
  });
  expect(await screen.findByText("Saved.")).toBeInTheDocument();
  return mockedPut.mock.calls;
}

describe("HardwarePanel dirty check", () => {
  beforeEach(() => {
    mockedPut.mockResolvedValue({ status: "ok" });
  });

  // The panel opens clean with NICs carrying options it has no control for and
  // no vga line: either would make it dirty if it were rebuilt from the fields.
  it("sends only what was edited: a NIC as stored but for the edited option, and vga as picked, and not the other NIC", async () => {
    const save = await renderPanel(nicVM());
    expect(save).toBeDisabled();
    const vga = control(document.body, "Graphics card");
    // No vga line reads as Proxmox's default, not as a type it may not be;
    // no scsihw and no ostype read as the ones Proxmox runs.
    expect(vga).toHaveValue("");
    expect(control(document.body, "SCSI controller")).toHaveValue("lsi");
    expect(control(document.body, "OS type")).toHaveValue("other");
    expect(screen.queryByText("Edited")).not.toBeInTheDocument();

    moveNet0ToVmbr1();
    fill(vga, "qxl");
    // A row's fields can be shut again, so the edited row says so itself,
    // and only that row.
    expect(within(nicCard("net0")).getByText("Edited")).toBeInTheDocument();
    expect(screen.getAllByText("Edited")).toHaveLength(1);

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        { fields: { digest: DIGEST, net0: NET0_ON_VMBR1, vga: "qxl" } },
      ],
    ]);
  });

  it("keeps the vga options it has no control for when the type changes", async () => {
    const save = await renderPanel(nicVM({ vga: "std,clipboard=vnc" }));
    expect(save).toBeDisabled();

    fill(control(document.body, "Graphics card"), "qxl");

    expect(await saveAndGetFields(save)).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, vga: "qxl,clipboard=vnc" } }],
    ]);
  });

  // The agent's bare "1" is its enabled flag, which the panel once read as
  // off; and each of the three keeps the options it has no control for.
  it("reads the agent, a CD/DVD drive and the machine as stored, and rebuilds each on it, changing only what was edited", async () => {
    const save = await renderPanel(
      nicVM({
        agent: "1,fstrim_cloned_disks=1,type=isa",
        ide2: "store01:iso/install.iso,media=cdrom,size=600M",
        machine: "pc-q35-9.2+pve1,viommu=virtio",
      }),
    );
    expect(save).toBeDisabled();
    expect(screen.getByRole("checkbox", { name: "Agent" })).toBeChecked();
    const cdrom = screen
      .getByText("ide2", { exact: true })
      .parentElement?.parentElement?.querySelector("select");
    if (!cdrom) throw new Error("no CD/DVD select for ide2");

    // The ISO first, alone: a dirty check that missed it would hide behind
    // the edits after it.
    fill(cdrom, "none");
    expect(save).toBeEnabled();
    await user.click(screen.getByRole("checkbox", { name: "FSTRIM" }));
    fill(control(document.body, "Machine"), "q35");

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        {
          fields: {
            digest: DIGEST,
            agent: "1,type=isa",
            ide2: "none,media=cdrom,size=600M",
            machine: "q35,viommu=virtio",
          },
        },
      ],
    ]);
  });

  // FSTRIM shows only while the agent is on, and Proxmox ignores it while
  // the agent is off: ticked then, it is no edit.
  it("sends nothing for an FSTRIM ticked on an agent turned off again", async () => {
    const save = await renderPanel(nicVM());
    const agent = screen.getByRole("checkbox", { name: "Agent" });

    await user.click(agent);
    await user.click(screen.getByRole("checkbox", { name: "FSTRIM" }));
    expect(save).toBeEnabled();
    await user.click(agent);

    expect(save).toBeDisabled();
  });

  // Proxmox refuses an Intel vIOMMU beside a machine type without q35, so a
  // switch to one takes it off, and says so before Save.
  it("says that a machine type without q35 takes the Intel vIOMMU off, and sends it without", async () => {
    const save = await renderPanel(
      nicVM({ machine: "q35,viommu=intel,aw-bits=48" }),
    );
    const note = /Intel vIOMMU needs a q35 machine type/;
    expect(screen.queryByText(note)).not.toBeInTheDocument();

    fill(control(document.body, "Machine"), "pc");
    expect(screen.getByText(note)).toBeInTheDocument();

    expect(await saveAndGetFields(save)).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, machine: "pc" } }],
    ]);
  });

  // pve-startup-order takes the order bare; read as a key, it was dropped
  // from any startup edit.
  it("keeps a bare startup order when a delay is edited", async () => {
    const save = await renderPanel(nicVM({ startup: "1,up=30" }));
    expect(save).toBeDisabled();
    expect(control(document.body, "Startup order")).toHaveValue(1);

    fill(control(document.body, "Up delay (s)"), "45");

    expect(await saveAndGetFields(save)).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, startup: "1,up=45" } }],
    ]);
  });

  it("deletes vga when it is set back to the default", async () => {
    const save = await renderPanel(nicVM({ vga: "qxl" }));
    const vga = control(document.body, "Graphics card");
    expect(vga).toHaveValue("qxl");

    fill(vga, "");

    expect(await saveAndGetFields(save)).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, delete: "vga" } }],
    ]);
  });

  // qemu-server refuses "" for the integers cores and sockets, and for the
  // memory property string, and the whole Save with it. Deleted, cores and
  // sockets read as their default of 1; memory would drop to 512 MiB, so an
  // empty one holds Save instead.
  it("deletes cores and sockets cleared, and holds Save while memory is empty", async () => {
    const save = await renderPanel(nicVM({ sockets: 2 }));
    const memory = control(document.body, "Memory (MiB)");

    fill(memory, "");
    expect(save).toBeDisabled();
    expect(
      screen.getByText(/Memory is empty, so Save is held/),
    ).toBeInTheDocument();
    fill(memory, "2048");
    fill(control(document.body, "Cores"), "");
    fill(control(document.body, "Sockets"), "");

    expect(await saveAndGetFields(save)).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, delete: "cores,sockets" } }],
    ]);
  });

  // IDE takes no iothread and VirtIO Block no ssd: one ticked on such a disk
  // failed the whole Save.
  it("offers SSD and IO thread only on a disk whose bus takes them", async () => {
    await renderPanel(
      nicVM({
        ide0: "store01:vm-101-disk-3,size=8G",
        virtio0: "store01:vm-101-disk-4,size=8G",
      }),
    );
    const box = (key: string, name: string) =>
      within(diskCard(key)).getByRole("checkbox", { name });
    expect(box("ide0", "IO thread")).toBeDisabled();
    expect(box("ide0", "SSD emulation")).toBeEnabled();
    expect(box("virtio0", "SSD emulation")).toBeDisabled();
    expect(box("virtio0", "IO thread")).toBeEnabled();
  });

  // ssd=on is as true to Proxmox as ssd=1 (parse_boolean): the disk opens
  // clean, and an edit to another option keeps it as stored.
  it("reads a disk's ssd=on as ticked and keeps it on another edit", async () => {
    const save = await renderPanel(
      nicVM({ scsi0: "store01:vm-101-disk-0,ssd=on,size=32G" }),
    );
    expect(save).toBeDisabled();
    const card = diskCard("scsi0");
    expect(
      within(card).getByRole("checkbox", { name: "SSD emulation" }),
    ).toBeChecked();

    fill(control(card, "Cache"), "writeback");
    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        {
          fields: {
            digest: DIGEST,
            scsi0: "store01:vm-101-disk-0,ssd=on,size=32G,cache=writeback",
          },
        },
      ],
    ]);
  });

  // 09.11: the MAC was read-only. An edit rewrites it where it is stored,
  // keeping trunks and the rest; one Proxmox refuses (multicast) holds Save.
  it("replaces a NIC's MAC in place, keeping its trunks, and holds Save on a multicast one", async () => {
    const save = await renderPanel(nicVM());
    const mac = control(nicCard("net0"), "MAC address");

    fill(mac, "03:00:00:00:00:91");
    expect(save).toBeDisabled();
    expect(screen.getByText(/Save is held/)).toBeInTheDocument();

    fill(mac, "02:00:00:00:00:91");
    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        {
          fields: {
            digest: DIGEST,
            net0: NET0.replace(MAC0, "02:00:00:00:00:91"),
          },
        },
      ],
    ]);
  });

  // 09.15: a hibernated VM's saved state had no row. Remove asks, then
  // deletes it through the detach route at once, as an unused disk.
  it("shows a hibernation VM state, and deletes it on a confirmed Remove", async () => {
    mockedPost.mockResolvedValue({ upid: "", status: "completed" });
    await renderPanel(nicVM({ vmstate: "store01:vm-101-state-suspend" }));
    const row = screen.getByText("vmstate", { exact: true }).parentElement;
    if (!row) throw new Error("no row for vmstate");
    expect(within(row).getByText("Hibernation VM state")).toBeInTheDocument();

    await user.click(
      within(row).getByRole("button", { name: "Remove vmstate" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent(/permanently lost/);
    await user.click(
      within(dialog).getByRole("button", { name: "Remove state" }),
    );

    await waitFor(() => {
      expect(mockedPost.mock.calls).toEqual([
        [DETACH_URL, { disk: "vmstate" }],
      ]);
    });
  });

  // 09.13: the EFI row had Remove only. Enroll asks first, for BitLocker,
  // then stages ms-cert=2023k on the stored value for Save.
  it("enrolls the 2023 certificates on an EFI disk, keeping its other keys", async () => {
    const efi = "store01:vm-101-disk-2,efitype=4m,pre-enrolled-keys=1,size=4M";
    const save = await renderPanel(nicVM({ efidisk0: efi }));

    await user.click(
      screen.getByRole("button", { name: "Enroll updated certificates" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent(/BitLocker/);
    await user.click(within(dialog).getByRole("button", { name: "Enroll" }));

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        { fields: { digest: DIGEST, efidisk0: `${efi},ms-cert=2023k` } },
      ],
    ]);
  });

  // 09.10: the disk editor takes Proxmox's options through lib/drive-options,
  // so a key it has no control for (serial=) is kept as stored.
  it("sends a read limit on a disk, keeping its serial", async () => {
    const save = await renderPanel(
      nicVM({ scsi0: "store01:vm-101-disk-0,serial=disk01,size=32G" }),
    );
    fill(control(diskCard("scsi0"), "Read limit (MB/s)"), "50");

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        {
          fields: {
            digest: DIGEST,
            scsi0: "store01:vm-101-disk-0,serial=disk01,size=32G,mbps_rd=50",
          },
        },
      ],
    ]);
  });

  // No memory line runs at $memory_fmt's default of 512 MiB (Memory.pm), so
  // that is what the field shows, and the panel opens clean on it.
  it("shows an absent memory as Proxmox's default of 512", async () => {
    const config = nicVM();
    delete config["memory"];
    const save = await renderPanel(config);
    expect(control(document.body, "Memory (MiB)")).toHaveValue(512);
    expect(save).toBeDisabled();
  });

  // The "(current)" option comes from the STORED value, which stands here for
  // one newer than the lists (Proxmox's own enums today). It shows as the
  // value, so the panel opens clean, and picking another does not take it out
  // of the list: it can be picked back, and is then no change at all. React
  // would otherwise show the FIRST option of a select whose value matches none.
  it("keeps a stored value it has no option for as the current one: shown on open, offered after another is picked, and never sent with another edit", async () => {
    // The node's bridges, so that a NIC's Bridge is a select.
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === STORAGE_URL
          ? [imageStorage]
          : path === BRIDGES_URL
            ? [{ iface: "vmbr0" }, { iface: "vmbr1" }]
            : [],
      ),
    );
    const save = await renderPanel(
      nicVM({
        net2: "pcnet=02:00:00:00:00:03,bridge=vmbr9",
        // No bridge: qemu's user-mode network, which no bridge stands for.
        net3: "virtio=02:00:00:00:00:04",
        vga: "qxl2",
        keyboard: "ko",
        audio0: "device=es1370,driver=none",
        vmstatestorage: "store09",
        watchdog: "model=diag288,action=inject-nmi",
        // Beside an option, so that the type alone is what is current.
        machine: "pc-q35-8.1,viommu=virtio",
        scsihw: "megasas2",
        ostype: "win12",
        cpu: "EPYC-Genoa-v9",
        bios: "ovmf2",
        scsi0: "store01:vm-101-disk-0,cache=unsafe2,size=32G",
      }),
    );
    expect(save).toBeDisabled();
    // The bridge list arrives on a query of its own.
    await waitFor(() => {
      expect(control(nicCard("net3"), "Bridge").tagName).toBe("SELECT");
    });
    expect(control(nicCard("net3"), "Bridge")).toHaveValue("");
    // The Advanced Options section starts closed.
    await user.click(screen.getByText("Advanced options"));

    const stored: [
      name: string,
      select: () => HTMLElement,
      stored: string,
      other: string,
      otherLabel: string,
    ][] = [
      [
        "NIC model",
        () => control(nicCard("net2"), "Model"),
        "pcnet",
        "e1000",
        "Intel E1000",
      ],
      [
        "NIC bridge",
        () => control(nicCard("net2"), "Bridge"),
        "vmbr9",
        "vmbr0",
        "vmbr0",
      ],
      [
        "machine type",
        () => control(document.body, "Machine"),
        "pc-q35-8.1",
        "q35",
        "Q35",
      ],
      [
        "SCSI controller",
        () => control(document.body, "SCSI controller"),
        "megasas2",
        "pvscsi",
        "VMware PVSCSI",
      ],
      [
        "vga type",
        () => control(document.body, "Graphics card"),
        "qxl2",
        "std",
        "Standard VGA",
      ],
      [
        "keyboard layout",
        () => control(document.body, "Keyboard layout"),
        "ko",
        "de",
        "de",
      ],
      [
        "VM state storage",
        () => control(document.body, "VM state storage"),
        "store09",
        "store01",
        "store01 (lvmthin)",
      ],
      [
        "watchdog device",
        () => screen.getByRole("combobox", { name: "Watchdog device" }),
        "diag288",
        "ib700",
        "iBASE 700",
      ],
      [
        "watchdog action",
        () => screen.getByRole("combobox", { name: "Watchdog action" }),
        "inject-nmi",
        "reset",
        "Reset",
      ],
      [
        "OS type",
        () => control(document.body, "OS type"),
        "win12",
        "l26",
        "Linux 2.6+",
      ],
      [
        "CPU type",
        () => control(document.body, "CPU type"),
        "EPYC-Genoa-v9",
        "host",
        "host",
      ],
      [
        "BIOS",
        () => control(document.body, "BIOS"),
        "ovmf2",
        "seabios",
        "SeaBIOS (legacy)",
      ],
      [
        "audio device",
        () => control(document.body, "Audio"),
        "es1370",
        "AC97",
        "AC97",
      ],
      [
        "disk cache",
        () => control(diskCard("scsi0"), "Cache"),
        "unsafe2",
        "none",
        "No cache (none)",
      ],
    ];
    for (const [name, select, was, other, otherLabel] of stored) {
      const el = select();
      expect(el, `${name} opens on the stored value`).toHaveValue(was);
      // The storage list arrives on a query of its own.
      await within(el).findByText(otherLabel);

      fill(el, other);
      expect(el).toHaveValue(other);
      expect(save, `${name} change is a change`).toBeEnabled();
      expect(
        within(el).getByRole("option", { name: `${was} (current)` }),
      ).toBeInTheDocument();

      fill(el, was);
      expect(el).toHaveValue(was);
      expect(save, `${name} picked back is no change`).toBeDisabled();
    }

    // Another edit carries none of them, and keeps the audio driver option it
    // has no control for beside the device it does.
    moveNet0ToVmbr1();
    fill(control(document.body, "Audio"), "AC97");

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        {
          fields: {
            digest: DIGEST,
            net0: NET0_ON_VMBR1,
            audio0: "device=AC97,driver=none",
          },
        },
      ],
    ]);
    // 9-10 s alone on a loaded box: 45 s keeps a 4x margin (Testing budget rule 6).
  }, 45_000);

  // Proxmox refuses a key that is both set and deleted ("you can't use
  // '-net1' and -delete net1' at the same time", $update_vm_api in
  // src/PVE/API2/Qemu.pm), which fails the whole Save. A NIC, a CD/DVD drive
  // and a disk, with a resize on it, edited and then removed are sent as the
  // removal alone, in one Save beside the same edits on ones that are kept, so
  // that the edits really are sent when nothing removes them. A resize is a
  // request of its own, sent once the config write succeeds, and for a disk
  // the same Save removes it would race the delete.
  it("sends only the removal for a NIC, CD/DVD drive or disk edited and then removed, and the edit for one that is kept", async () => {
    const save = await renderPanel(
      nicVM({
        scsi0: "store01:vm-101-disk-0,size=32G",
        scsi1: "store01:vm-101-disk-1,size=16G",
        ide2: "store01:iso/install.iso,media=cdrom",
      }),
    );

    fill(control(nicCard("net1"), "Bridge"), "vmbr3");
    fill(control(nicCard("net0"), "Bridge"), "vmbr9");
    await user.click(
      within(nicCard("net0")).getByRole("button", { name: /remove/i }),
    );
    fill(control(diskCard("scsi0"), "Cache"), "writeback");
    fill(control(diskCard("scsi1"), "Cache"), "writeback");
    fill(control(diskCard("scsi1"), "Resize to"), "40G");
    await user.click(
      within(diskRow("scsi1")).getByRole("button", { name: /remove/i }),
    );
    const cdrom = diskRow("ide2").parentElement?.querySelector("select");
    if (!cdrom) throw new Error("no CD/DVD select for ide2");
    fill(cdrom, "none");
    await user.click(
      within(diskRow("ide2")).getByRole("button", { name: /remove/i }),
    );

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        {
          fields: {
            digest: DIGEST,
            net1: "e1000=02:00:00:00:00:02,bridge=vmbr3,firewall=on,queues=2",
            scsi0: "store01:vm-101-disk-0,size=32G,cache=writeback",
            delete: "net0,ide2,scsi1",
          },
        },
      ],
    ]);
    // Save issues a resize as the config write succeeds, so by the time
    // "Saved." shows, one would have been sent.
    expect(mockedPost).not.toHaveBeenCalled();
  });

  it("sends a resize for a disk that is kept, and no config write for it", async () => {
    mockedPost.mockResolvedValue({ upid: "", status: "completed" });
    const save = await renderPanel(
      nicVM({ scsi0: "store01:vm-101-disk-0,size=32G" }),
    );

    fill(control(diskCard("scsi0"), "Resize to"), "40G");
    expect(save).toBeEnabled();
    await user.click(save);

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost.mock.calls).toEqual([
      [RESIZE_URL, { disk: "scsi0", size: "40G" }],
    ]);
    expect(
      await screen.findByText("Disk resized successfully."),
    ).toBeInTheDocument();
    // A resize alone changes nothing the config write carries.
    expect(mockedPut).not.toHaveBeenCalled();
  });

  // The resize is a task: "resized" waits for it to end, as the container
  // tab's does, and a failed one is Proxmox's error.
  it.each([
    ["OK", "Disk resized successfully."],
    ["lvextend failed", "Task failed: lvextend failed"],
  ])("waits for the resize task, ending %s", async (exitStatus, said) => {
    const task = deferred<unknown>();
    mockedPost.mockResolvedValue({ upid: "UPID:pve-01:1", status: "ok" });
    const save = await renderPanel(
      nicVM({ scsi0: "store01:vm-101-disk-0,size=32G" }),
    );
    const base = mockedGet.getMockImplementation();
    mockedGet.mockImplementation((path) =>
      path.startsWith(`/api/v1/clusters/${CLUSTER}/tasks/`)
        ? task.promise
        : (base?.(path) ?? Promise.reject(new Error(`GET ${path}`))),
    );

    fill(control(diskCard("scsi0"), "Resize to"), "40G");
    await user.click(save);
    expect(await screen.findByText("Task running…")).toBeVisible();
    expect(screen.queryByText("Disk resized successfully.")).toBeNull();
    // A second Save while the task runs sends no second resize.
    await user.click(save);
    expect(mockedPost).toHaveBeenCalledTimes(1);

    task.resolve({ status: "stopped", exit_status: exitStatus });
    expect(await screen.findByText(said)).toBeVisible();
    expect(screen.queryByText("Disk resized successfully.") !== null).toBe(
      exitStatus === "OK",
    );
  });

  // 09.19: a config changed since the panel read it was overwritten. The
  // write carries the loaded digest, and a resize, which changes the digest,
  // waits for a write that succeeds.
  it("sends the loaded digest, says to reload when Proxmox refuses it, and resizes only after a write that succeeds", async () => {
    mockedPut.mockRejectedValueOnce(
      new ApiClientError(502, {
        error: "Bad Gateway",
        message: "checksum mismatch (file change by other user?)",
      }),
    );
    mockedPost.mockResolvedValue({ upid: "", status: "completed" });
    const save = await renderPanel(
      nicVM({ scsi0: "store01:vm-101-disk-0,size=32G" }),
    );
    fill(control(document.body, "Cores"), "4");
    fill(control(diskCard("scsi0"), "Resize to"), "40G");
    await user.click(save);

    expect(
      await screen.findByText(
        "checksum mismatch (file change by other user?) Reload and save again.",
      ),
    ).toBeInTheDocument();
    expect(mockedPut.mock.calls).toEqual([
      [CONFIG_URL, { fields: { cores: "4", digest: DIGEST } }],
    ]);
    expect(mockedPost).not.toHaveBeenCalled();

    await user.click(save);
    await waitFor(() => {
      expect(mockedPost.mock.calls).toEqual([
        [RESIZE_URL, { disk: "scsi0", size: "40G" }],
      ]);
    });
    expect(mockedPost.mock.invocationCallOrder[0]).toBeGreaterThan(
      mockedPut.mock.invocationCallOrder[1] ?? Infinity,
    );
  });

  // Reload reads the config again, which the query would keep for 5
  // minutes: the form then shows the change the Save was refused over.
  it("reloads the configuration from the refusal's Reload button", async () => {
    mockedPut.mockRejectedValueOnce(
      new ApiClientError(502, {
        error: "Bad Gateway",
        message: "checksum mismatch (file change by other user?)",
      }),
    );
    const save = await renderPanel(nicVM());
    fill(control(document.body, "Cores"), "4");
    await user.click(save);
    serverConfig = {
      ...serverConfig,
      cores: 6,
      digest: "bbccddeeff00112233445566778899aabbccddee",
    };
    await user.click(await screen.findByRole("button", { name: "Reload" }));

    await waitFor(() => {
      expect(control(document.body, "Cores")).toHaveValue(6);
    });
  });

  // One Save resizes each disk with a request of its own over one mutation,
  // whose state holds only the last: a failure is kept per disk, and named.
  it("names the disk whose resize failed when one Save resizes two", async () => {
    mockedPost.mockImplementation((_path: string, body: unknown) =>
      (body as { disk: string }).disk === "scsi1"
        ? Promise.reject(new Error("Refused for a reason"))
        : Promise.resolve({ upid: "", status: "completed" }),
    );
    const save = await renderPanel(
      nicVM({
        scsi0: "store01:vm-101-disk-0,size=32G",
        scsi1: "store01:vm-101-disk-1,size=16G",
      }),
    );

    fill(control(diskCard("scsi0"), "Resize to"), "40G");
    fill(control(diskCard("scsi1"), "Resize to"), "20G");
    await user.click(save);

    expect(
      await screen.findByText("Resize failed: scsi1: Refused for a reason"),
    ).toBeInTheDocument();
    expect(mockedPost).toHaveBeenCalledTimes(2);
    expect(screen.queryByText(/Resize failed: scsi0/)).toBeNull();
  });

  // Proxmox refuses a boot order naming a device the same request deletes,
  // but only after it has written the deletes (and possibly other options)
  // to the VM's pending changes, which then apply later anyway. So a device
  // this Save removes is left out of the boot order it sends; and since
  // Proxmox drops a deleted device from the stored order by itself, the
  // order left over is compared with the stored one without it.
  function bootVM(): Record<string, unknown> {
    return nicVM({
      scsi0: "store01:vm-101-disk-0,size=32G",
      scsi1: "store01:vm-101-disk-1,size=16G",
      boot: "order=scsi0;scsi1;net0",
    });
  }
  const SCSI1_BOOT = "Disk (scsi1) — store01, 16G";
  const NET0_BOOT = "Network (net0) — vmbr0";

  async function moveEarlierInBoot(label: string) {
    await user.click(
      screen.getByRole("button", {
        name: `Move ${label} earlier in the boot order`,
      }),
    );
  }

  async function removeScsi0() {
    await user.click(
      within(diskRow("scsi0")).getByRole("button", { name: /remove/i }),
    );
  }

  // A legacy boot value is what Proxmox boots by (bootorder_from_legacy): the
  // devices it boots are ticked, the panel says so and opens clean, and an
  // order is written only when the order is changed.
  it("ticks what a legacy boot line boots, and sends an order only on a reorder", async () => {
    const save = await renderPanel({
      ...bootVM(),
      boot: "cdn",
      bootdisk: "scsi1",
      ide2: "store01:iso/install.iso,media=cdrom",
    });
    expect(save).toBeDisabled();
    expect(screen.getByText(/legacy boot setting \(cdn\)/)).toBeInTheDocument();
    for (const [device, ticked] of [
      ["scsi1", true],
      ["ide2", true],
      ["net0", true],
      ["net1", true],
      ["scsi0", false],
    ] as const) {
      const box = document.getElementById(`boot-${device}`);
      if (ticked) expect(box, device).toBeChecked();
      else expect(box, device).not.toBeChecked();
    }

    await moveEarlierInBoot(NET0_BOOT);

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        { fields: { digest: DIGEST, boot: "order=scsi1;net0;ide2;net1" } },
      ],
    ]);
  });

  it("sends a reordered boot order when every device in it is kept", async () => {
    const save = await renderPanel(bootVM());

    await moveEarlierInBoot(SCSI1_BOOT);

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        { fields: { digest: DIGEST, boot: "order=scsi1;scsi0;net0" } },
      ],
    ]);
  });

  it("sends no boot order when a reorder is undone by removing the disk it moved past", async () => {
    const save = await renderPanel(bootVM());

    await moveEarlierInBoot(SCSI1_BOOT);
    await removeScsi0();

    expect(await saveAndGetFields(save)).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, delete: "scsi0" } }],
    ]);
  });

  it("sends a reordered boot order without the disk the same Save removes", async () => {
    const save = await renderPanel(bootVM());

    await moveEarlierInBoot(NET0_BOOT);
    await moveEarlierInBoot(NET0_BOOT);
    await removeScsi0();

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        {
          fields: { digest: DIGEST, boot: "order=net0;scsi1", delete: "scsi0" },
        },
      ],
    ]);
  });

  it("sends a reordered boot order without the NIC the same Save removes", async () => {
    const save = await renderPanel(bootVM());

    await moveEarlierInBoot(SCSI1_BOOT);
    await user.click(
      within(nicCard("net0")).getByRole("button", { name: /remove/i }),
    );

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        {
          fields: { digest: DIGEST, boot: "order=scsi1;scsi0", delete: "net0" },
        },
      ],
    ]);
  });

  // verify_bootdev refuses an EFI disk or a TPM state in a boot order, and
  // $update_vm_api a device the VM does not have, which a stored order can
  // still name. So none of them is listed, and an order sent leaves it out.
  it("lists no EFI disk, TPM state or missing device in the boot order, and sends a reorder without them", async () => {
    const save = await renderPanel({
      ...bootVM(),
      efidisk0: "store01:vm-101-disk-2,efitype=4m,size=4M",
      tpmstate0: "store01:vm-101-disk-3,size=4M,version=v2.0",
      boot: "order=scsi0;scsi5;scsi1;net0",
    });
    expect(save).toBeDisabled();
    for (const device of ["efidisk0", "tpmstate0", "scsi5"]) {
      expect(document.getElementById(`boot-${device}`)).toBeNull();
    }

    await moveEarlierInBoot(SCSI1_BOOT);

    expect(await saveAndGetFields(save)).toEqual([
      [
        CONFIG_URL,
        { fields: { digest: DIGEST, boot: "order=scsi1;scsi0;net0" } },
      ],
    ]);
  });

  it("sends no boot order for a ticked disk removed without a reorder", async () => {
    const save = await renderPanel(bootVM());

    await removeScsi0();
    // The removal leaves scsi0 ticked in the boot list: leaving it out of
    // the order is Save's doing, not the list's.
    expect(document.getElementById("boot-scsi0")).toBeChecked();

    expect(await saveAndGetFields(save)).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, delete: "scsi0" } }],
    ]);
  });

  // Removing a cloud-init drive frees its volume, where removing an ISO
  // drive only empties the slot, so only it asks first.
  it("asks before staging a cloud-init drive's removal, naming its volume, and offers no ISO for it", async () => {
    const save = await renderPanel(
      nicVM({ ide2: "store01:vm-101-cloudinit,media=cdrom" }),
    );
    const row = () => {
      const label = screen.getByText("ide2", { exact: true }).parentElement;
      if (!label) throw new Error("no row for ide2");
      return label;
    };
    expect(within(row()).getByText("Cloud-init drive")).toBeInTheDocument();
    expect(row().parentElement?.querySelector("select")).toBeNull();

    await user.click(within(row()).getByRole("button", { name: /remove/i }));
    let dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("store01:vm-101-cloudinit");
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(save).toBeDisabled();

    await user.click(within(row()).getByRole("button", { name: /remove/i }));
    dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Remove drive" }),
    );
    expect(
      within(row()).getByText(/marked for\s+removal/i),
    ).toBeInTheDocument();
    // The Remove that opened it is gone: focus stays with the drives.
    await waitFor(() => {
      expect(
        screen.getByRole("region", { name: "CD/DVD drives" }),
      ).toHaveFocus();
    });

    // Undone, it is as it was; removed again, Save deletes it.
    await user.click(within(row()).getByRole("button", { name: "Undo" }));
    expect(save).toBeDisabled();
    await user.click(within(row()).getByRole("button", { name: /remove/i }));
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Remove drive",
      }),
    );

    expect(await saveAndGetFields(save)).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, delete: "ide2" } }],
    ]);
  });

  // $update_vm_api lets only root@pam set a serial port that is not a
  // socket, or delete one, and Nexara's API token never is root@pam.
  it("offers only a socket to add, saying why, and no Remove for a host serial port", async () => {
    await renderPanel(nicVM({ serial0: "/dev/ttyS0", serial1: "socket" }));
    const host = screen.getByText("serial0", { exact: true }).parentElement;
    if (!host) throw new Error("no row for serial0");
    expect(
      within(host).getByText(/only root@pam can remove it/),
    ).toBeInTheDocument();
    expect(within(host).queryAllByRole("button")).toEqual([]);
    expect(
      within(diskRow("serial1")).getByRole("button", { name: /remove/i }),
    ).toBeEnabled();

    await user.click(screen.getByRole("button", { name: /add device/i }));
    await user.click(
      await screen.findByRole("menuitem", { name: /serial port/i }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByRole("option", { name: /ttyS0/ }),
    ).toBeDisabled();
    expect(
      within(dialog).getByRole("option", { name: /socket/i }),
    ).toBeEnabled();
    expect(dialog).toHaveTextContent(/only for root@pam/);
  });
});

describe("HardwarePanel USB devices", () => {
  const USB_URL = `/api/v1/clusters/${CLUSTER}/nodes/pve-01/hardware/usb`;
  const MAPPINGS_URL = `/api/v1/clusters/${CLUSTER}/nodes/pve-01/usb-mappings`;

  beforeEach(() => {
    // A raw port passthrough, set in Proxmox by root; a mapped device; and a
    // SPICE port.
    serverConfig = {
      digest: DIGEST,
      cores: 2,
      memory: 2048,
      scsi0: "store01:vm-101-disk-0,size=32G",
      usb0: "host=1-2",
      usb1: "mapping=usbdev01,usb3=1",
      usb2: "spice",
    };
    mockedList.mockImplementation((path: string) => {
      if (path === STORAGE_URL) return Promise.resolve([imageStorage]);
      if (path === USB_URL)
        return Promise.resolve([
          {
            busnum: 1,
            devnum: 3,
            port: "2",
            prodid: "5678",
            vendid: "1234",
            // The device names itself; the row shows it cleaned.
            product: "Example Serial‮ Adapter",
            manufacturer: "Example Corp",
            speed: "12",
            class: 0,
            usbpath: "2",
            level: 1,
          },
        ]);
      if (path === MAPPINGS_URL)
        return Promise.resolve([
          {
            id: "usbdev01",
            description: "Example Radio",
            map: ["id=abcd:ef01,node=pve-01"],
            errors: [],
          },
        ]);
      return Promise.resolve([]);
    });
    mockedPut.mockResolvedValue({ status: "ok" });
  });

  it("will not offer to remove a raw passthrough, and says why, but removes a mapped device on Save", async () => {
    renderWithProviders(<HardwarePanel {...props} />);
    await screen.findByText("usb0");

    // The raw row has no button to find it by, so by its key's own row.
    const label = screen.getByText("usb0", { exact: true });
    const row = label.parentElement;
    if (!row) throw new Error("no row for usb0");
    // Named from the node's own USB list.
    expect(
      await within(row).findByText("Example Serial Adapter (1-2)"),
    ).toBeInTheDocument();
    // The reason in place of the action, as text — a disabled button's title
    // never shows — and nothing to press.
    expect(
      within(row).getByText(/only root@pam can remove it/),
    ).toBeInTheDocument();
    expect(within(row).queryAllByRole("button")).toEqual([]);

    // A mapping and a SPICE port can go: Proxmox checks Mapping.Use and
    // VM.Config.HWType for those, not root.
    expect(
      within(diskRow("usb1")).getByRole("button", { name: /remove/i }),
    ).toBeEnabled();
    expect(within(diskRow("usb1")).getByText("Mapped")).toBeInTheDocument();
    expect(within(diskRow("usb1")).getByText("usbdev01")).toBeInTheDocument();
    expect(
      within(diskRow("usb2")).getByRole("button", { name: /remove/i }),
    ).toBeEnabled();

    await user.click(
      within(diskRow("usb1")).getByRole("button", { name: /remove/i }),
    );
    await user.click(screen.getByText("Save changes", { selector: "button" }));

    expect(mockedPut.mock.calls).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, delete: "usb1" } }],
    ]);
  });

  // Each add is staged until Save, so the next dialog has to count the staged
  // ones as taken — otherwise the second lands on the first's slot and
  // silently replaces it. CD/DVD drives are staged apart from other devices,
  // so the slot count has to see them too, or the second drive replaces the
  // first.
  it("puts two devices of a kind added before a Save into two slots: USB devices and CD/DVD drives", async () => {
    renderWithProviders(<HardwarePanel {...props} />);
    await screen.findByText("usb0");

    async function add(
      menuItem: RegExp,
      pick?: (dialog: HTMLElement) => Promise<void>,
    ) {
      await user.click(screen.getByRole("button", { name: /add device/i }));
      await user.click(await screen.findByRole("menuitem", { name: menuItem }));
      const dialog = await screen.findByRole("dialog");
      await pick?.(dialog);
      await user.click(within(dialog).getByRole("button", { name: "Add" }));
    }
    await add(/usb device/i, async (dialog) => {
      await user.click(
        within(dialog).getByRole("radio", { name: /mapped device/i }),
      );
      fill(await within(dialog).findByLabelText("Mapping"), "usbdev01");
    });
    await add(/usb device/i, async (dialog) => {
      await user.click(
        within(dialog).getByRole("radio", { name: /spice port/i }),
      );
    });
    await add(/cd\/dvd drive/i);
    await add(/cd\/dvd drive/i);
    await user.click(screen.getByText("Save changes", { selector: "button" }));

    expect(mockedPut.mock.calls).toEqual([
      [
        CONFIG_URL,
        {
          fields: {
            digest: DIGEST,
            usb3: "mapping=usbdev01,usb3=1",
            usb4: "spice,usb3=1",
            ide0: "none,media=cdrom",
            ide1: "none,media=cdrom",
          },
        },
      ],
    ]);
  });
});

// 09.12: USB, RNG and VirtioFS rows offered Remove only. Each Edit opens
// the device's dialog, stages the value built on the stored one, and Save
// writes it.
describe.each([
  {
    kind: "USB",
    key: "usb0",
    stored: "mapping=usbdev01",
    edit: async (dialog: HTMLElement) => {
      await user.click(within(dialog).getByLabelText("USB 3.0"));
    },
    sent: "mapping=usbdev01,usb3=1",
  },
  {
    kind: "RNG",
    key: "rng0",
    stored: "/dev/urandom,max_bytes=2048",
    edit: async (dialog: HTMLElement) => {
      await user.clear(within(dialog).getByLabelText(/^Limit/));
    },
    sent: "/dev/urandom,max_bytes=0",
  },
  {
    kind: "VirtioFS",
    key: "virtiofs0",
    stored: "share01,direct-io=1",
    edit: async (dialog: HTMLElement) => {
      await user.selectOptions(
        within(dialog).getByLabelText(/Cache/),
        "always",
      );
    },
    sent: "share01,direct-io=1,cache=always",
  },
])("HardwarePanel $kind edit", ({ key, stored, edit, sent }) => {
  it("stages the edit on the stored value, marks the row, and saves it", async () => {
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path.endsWith("/usb-mappings")
          ? [
              {
                id: "usbdev01",
                description: "",
                map: ["id=abcd:ef01,node=pve-01"],
                errors: [],
              },
            ]
          : [],
      ),
    );
    mockedPut.mockResolvedValue({ status: "ok" });
    const save = await renderPanel(nicVM({ [key]: stored }));

    await user.click(screen.getByRole("button", { name: `Edit ${key}` }));
    const dialog = await screen.findByRole("dialog");
    await edit(dialog);
    await user.click(
      await within(dialog).findByRole("button", { name: "Apply" }),
    );

    expect(
      within(
        screen.getByText(key, { exact: true }).parentElement ?? document.body,
      ).getByText("Edited"),
    ).toBeInTheDocument();
    expect(await saveAndGetFields(save)).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, [key]: sent } }],
    ]);
  });
});

describe("HardwarePanel PCI devices", () => {
  const PCI_URL = `/api/v1/clusters/${CLUSTER}/nodes/pve-01/hardware/pci`;

  beforeEach(() => {
    // A raw passthrough, set in Proxmox by root; a mapped device; and a
    // mapped device with a ROM file, which only root may set or remove.
    serverConfig = {
      digest: DIGEST,
      cores: 2,
      memory: 2048,
      scsi0: "store01:vm-101-disk-0,size=32G",
      hostpci0: "01:00,x-vga=1",
      hostpci1: "mapping=pcidev01,pcie=1",
      hostpci2: "mapping=pcidev02,romfile=vbios.bin",
    };
    mockedList.mockImplementation((path: string) => {
      if (path === STORAGE_URL) return Promise.resolve([imageStorage]);
      if (path === PCI_URL)
        return Promise.resolve([
          {
            id: "0000:01:00.0",
            class: "0x030000",
            // The device names itself; the row shows it cleaned.
            device_name: "Example‮ GPU",
            vendor_name: "Example Corp",
            device: "0x5678",
            vendor: "0x1234",
            iommugroup: 14,
          },
        ]);
      return Promise.resolve([]);
    });
    mockedPut.mockResolvedValue({ status: "ok" });
  });

  // 09.12: PCI rows offered Remove only. Edit rebuilds the device on its
  // stored value, so the API-only legacy-igd and driver survive it.
  it("edits a mapped device in place, keeping legacy-igd and driver", async () => {
    serverConfig = {
      ...serverConfig,
      hostpci1: "mapping=pcidev01,legacy-igd=1,driver=keep",
    };
    const served = mockedList.getMockImplementation();
    mockedList.mockImplementation((path) =>
      path.endsWith("/pci-mappings")
        ? Promise.resolve([
            {
              id: "pcidev01",
              description: "",
              map: ["id=1234:5678,node=pve-01,path=0000:01:00.0"],
              checks: [],
            },
          ])
        : (served?.(path) ?? Promise.resolve([])),
    );
    renderWithProviders(<HardwarePanel {...props} />);

    await user.click(
      await screen.findByRole("button", { name: "Edit hostpci1" }),
    );
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByLabelText("ROM-BAR"));
    await user.click(
      await within(dialog).findByRole("button", { name: "Apply" }),
    );
    await user.click(screen.getByText("Save changes", { selector: "button" }));

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    expect(mockedPut.mock.calls).toEqual([
      [
        CONFIG_URL,
        {
          fields: {
            digest: DIGEST,
            hostpci1: "mapping=pcidev01,legacy-igd=1,driver=keep,rombar=0",
          },
        },
      ],
    ]);
  });

  /** A row with no button to find it by: its key's own row. */
  function rowOf(key: string): HTMLElement {
    const row = screen.getByText(key, { exact: true }).parentElement;
    if (!row) throw new Error(`no row for ${key}`);
    return row;
  }

  it("will not offer to remove a raw passthrough or a ROM file, and says why, removes a mapped device on Save, and offers PCIe for a q35 machine type staged but not yet saved", async () => {
    renderWithProviders(<HardwarePanel {...props} />);
    await screen.findByText("hostpci0");

    // Named from the node's own PCI list — the whole device by function 0,
    // the domain qemu-server takes as optional filled in.
    expect(
      await within(rowOf("hostpci0")).findByText("Example GPU (01:00)"),
    ).toBeInTheDocument();
    expect(
      within(rowOf("hostpci0")).getByText(
        /Passed through directly; only root@pam can remove it/,
      ),
    ).toBeInTheDocument();
    expect(within(rowOf("hostpci0")).queryAllByRole("button")).toEqual([]);

    expect(
      within(rowOf("hostpci2")).getByText(
        /Uses a ROM file; only root@pam can remove it/,
      ),
    ).toBeInTheDocument();
    expect(within(rowOf("hostpci2")).queryAllByRole("button")).toEqual([]);

    // A mapping without a ROM file can go: Proxmox checks Mapping.Use and
    // VM.Config.HWType for it, not root.
    expect(
      within(diskRow("hostpci1")).getByRole("button", { name: /remove/i }),
    ).toBeEnabled();
    expect(within(diskRow("hostpci1")).getByText("Mapped")).toBeInTheDocument();
    expect(
      within(diskRow("hostpci1")).getByText("pcidev01"),
    ).toBeInTheDocument();

    await user.click(
      within(diskRow("hostpci1")).getByRole("button", { name: /remove/i }),
    );
    await user.click(screen.getByText("Save changes", { selector: "button" }));

    expect(mockedPut.mock.calls).toEqual([
      [CONFIG_URL, { fields: { digest: DIGEST, delete: "hostpci1" } }],
    ]);

    // The machine type is saved in the same write as a device added now, so
    // PCIe follows the staged one, not the one Proxmox has.
    fill(screen.getByDisplayValue("i440fx (default)"), "q35");
    await user.click(screen.getByRole("button", { name: /add device/i }));
    await user.click(
      await screen.findByRole("menuitem", { name: /pci device/i }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByLabelText(/^PCIe/)).toBeEnabled();
    expect(within(dialog).getByLabelText(/^PCIe/)).toBeChecked();
  });
});

// Each Options/CPU/Memory edit must keep Proxmox's own defaults for a setting
// the config never stored: hotplug network,disk,usb, cpu kvm64, and no balloon
// minimum meaning "delete the key" (balloon=0 removes the device).
describe("HardwarePanel Proxmox defaults on save", () => {
  beforeEach(() => {
    mockedPut.mockResolvedValue({ status: "ok" });
  });

  it.each([
    {
      name: "hotplug without a stored line saves the default set plus the tick",
      config: nicVM(),
      edit: () => user.click(document.getElementById("hp-memory") as Element),
      fields: { hotplug: "network,disk,usb,memory" },
    },
    {
      name: "a cleared balloon minimum is deleted, not written as 0",
      config: nicVM({ balloon: 512 }),
      edit: () => {
        fill(control(document.body, "Balloon minimum (MiB)"), "");
      },
      fields: { delete: "balloon" },
    },
    {
      name: "a CPU flag on a VM without a cpu line writes kvm64, not the wizard default",
      config: nicVM(),
      edit: () => {
        fill(screen.getByLabelText("pcid CPU flag"), "on");
      },
      fields: { cpu: "kvm64,flags=+pcid" },
    },
    // localtime was a box: it could not go back to Proxmox's default.
    {
      name: "local time for RTC set to No on a Windows VM writes 0",
      config: nicVM({ ostype: "win11" }),
      edit: () => {
        fill(control(document.body, "Use local time for RTC"), "0");
      },
      fields: { localtime: "0" },
    },
    {
      name: "local time for RTC set back to Default is deleted",
      config: nicVM({ localtime: 1 }),
      edit: () => {
        fill(control(document.body, "Use local time for RTC"), "");
      },
      fields: { delete: "localtime" },
    },
  ])("$name", async ({ config, edit, fields }) => {
    const save = await renderPanel(config);
    await edit();
    expect(await saveAndGetFields(save)).toEqual([
      [CONFIG_URL, { fields: { ...fields, digest: DIGEST } }],
    ]);
  });

  // A disk staged through the Add disk form shares one fields map with a
  // cloud-init drive, so its slot must not be offered as free.
  it("does not offer a slot a staged new disk will take to a cloud-init drive", async () => {
    await renderPanel(
      nicVM({ ide2: "none,media=cdrom", ide0: "store01:vm-100-disk-0" }),
    );
    for (let i = 0; i < 2; i++) {
      await user.click(screen.getByRole("button", { name: "Add disk" }));
      const form = screen.getByText("New hard disk").parentElement;
      if (!form) throw new Error("Add Disk form not found");
      if (i === 0) fill(within(form).getByDisplayValue("Select..."), "store01");
      await user.click(within(form).getByRole("button", { name: "Add" }));
    }
    await user.click(screen.getByRole("button", { name: /add device/i }));
    await user.click(
      await screen.findByRole("menuitem", { name: /cloud-init drive/i }),
    );
    const dialog = await screen.findByRole("dialog");
    const slot = within(dialog).getAllByRole("combobox")[1];
    expect(slot).toHaveValue("sata0");
  });

  it("gives a new disk the next SCSI index after a staged cloud-init drive took one", async () => {
    await renderPanel(
      nicVM({
        ide2: "none,media=cdrom",
        ide0: "store01:vm-100-disk-0",
        scsi0: "store01:vm-100-disk-1",
      }),
    );
    await user.click(screen.getByRole("button", { name: /add device/i }));
    await user.click(
      await screen.findByRole("menuitem", { name: /cloud-init drive/i }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getAllByRole("combobox")[1]).toHaveValue("scsi1");
    await user.click(within(dialog).getByRole("button", { name: "Add" }));

    await user.click(screen.getByRole("button", { name: "Add disk" }));
    const form = screen.getByText("New hard disk").parentElement;
    if (!form) throw new Error("Add Disk form not found");
    fill(within(form).getByDisplayValue("Select..."), "store01");
    await user.click(within(form).getByRole("button", { name: "Add" }));
    expect(screen.getByText("scsi2")).toBeInTheDocument();
  });
});

// localtime showed Off for a Windows VM, whose default is on (Cfg2Cmd/Timer.pm),
// and the options only root@pam may set ($check_vm_modify_config_perm) were not
// shown at all.
describe("HardwarePanel options as Proxmox shows them", () => {
  it("shows a Windows VM without localtime at Proxmox's default", async () => {
    await renderPanel(nicVM({ ostype: "win11" }));
    expect(control(document.body, "Use local time for RTC")).toHaveDisplayValue(
      "Default (Enabled for Windows)",
    );
  });

  it("shows a CPU affinity read-only", async () => {
    await renderPanel(nicVM({ affinity: "0-3" }));
    const affinity = control(document.body, "CPU affinity");
    expect(affinity).toHaveValue("0-3");
    expect(affinity).toHaveAttribute("readonly");
  });

  // Sorted as text, 9.2+pve1 was recommended over 11.0+pve2. The list comes in
  // the text order of a qemu-server before 9.0.17 (fix #6648).
  it("lists the node's machines newest first, named by their versions", async () => {
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === `/api/v1/clusters/${CLUSTER}/nodes/pve-01/machine-types`
          ? [
              { id: "pc-q35-9.2+pve1", type: "q35", version: "9.2+pve1" },
              { id: "pc-q35-11.0+pve2", type: "q35", version: "11.0+pve2" },
              { id: "pc-q35-10.0+pve1", type: "q35", version: "10.0+pve1" },
            ]
          : [],
      ),
    );
    await renderPanel(nicVM());
    const machine = control(document.body, "Machine");
    await waitFor(() => {
      expect(
        within(machine)
          .getAllByRole("option")
          .map((o) => o.textContent),
      ).toEqual([
        "q35 11.0+pve2 (recommended)",
        "q35 10.0+pve1",
        "q35 9.2+pve1",
        "q35 (generic)",
        "i440fx (generic)",
      ]);
    });
  });

  // A token may set allow-ksm from 9.1 (qemu-server 9.0.30): an older
  // cluster refuses the whole Save, so the tab does not offer it there.
  it.each([
    ["9.0", false],
    ["9.1", true],
  ])("on Proxmox VE %s offers Allow KSM: %s", async (release, offered) => {
    mockedGet.mockImplementation((path: string) =>
      path === CONFIG_URL
        ? Promise.resolve({ ...serverConfig })
        : path === `/api/v1/clusters/${CLUSTER}`
          ? Promise.resolve({ id: CLUSTER, pve_version: release })
          : Promise.reject(new Error(`unexpected GET ${path}`)),
    );
    await renderPanel(nicVM());

    await waitFor(() => {
      expect(
        screen.queryByRole("checkbox", { name: "Allow KSM page merging" }) !==
          null,
      ).toBe(offered);
    });
  });

  // Offered while the version is unknown; a toggle made then must not be sent
  // once the release turns out to be one that refuses it.
  it("drops an Allow KSM toggle made before the cluster loaded as a 9.0 one", async () => {
    let release: (v: unknown) => void = () => undefined;
    mockedGet.mockImplementation((path: string) =>
      path === CONFIG_URL
        ? Promise.resolve({ ...serverConfig })
        : path === `/api/v1/clusters/${CLUSTER}`
          ? new Promise((resolve) => {
              release = resolve;
            })
          : Promise.reject(new Error(`unexpected GET ${path}`)),
    );
    await renderPanel(nicVM());
    await user.click(
      await screen.findByRole("checkbox", { name: "Allow KSM page merging" }),
    );
    release({ id: CLUSTER, pve_version: "9.0" });

    await waitFor(() => {
      expect(
        screen.queryByRole("checkbox", { name: "Allow KSM page merging" }),
      ).toBeNull();
    });
    expect(
      screen.getByText("Save changes", { selector: "button" }),
    ).toBeDisabled();
  });
});

// A change Proxmox cannot make on a running VM waits for its next start, and
// the config read shows it as made: nothing said which values ran, and a
// queued removal vanished. Revert sends the group's queued keys alone.
describe("HardwarePanel pending changes", () => {
  it("shows a queued cores change now and next, a queued removal struck, and reverts cores alone", async () => {
    const pendingURL = `/api/v1/clusters/${CLUSTER}/vms/${VM}/pending`;
    serverConfig = { ...vmConfig(), cores: 4 };
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === STORAGE_URL
          ? [imageStorage]
          : path === pendingURL
            ? [
                { key: "cores", value: "2", pending: "4" },
                { key: "memory", value: "2048" },
                { key: "net1", value: "virtio,bridge=vmbr0", delete: 1 },
              ]
            : [],
      ),
    );
    mockedPut.mockResolvedValue({ status: "ok" });
    renderWithProviders(<HardwarePanel {...props} vmStatus="running" />);

    expect(await screen.findByText("cores: 2 → 4")).toBeInTheDocument();
    expect(screen.getByRole("spinbutton", { name: "Cores" })).toHaveValue(4);
    expect(
      within(
        screen.getByText("net1", { exact: true }).parentElement ??
          document.body,
      ).getByText("Removal pending"),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Revert cores" }));
    await waitFor(() => {
      expect(mockedPut.mock.calls).toEqual([
        [CONFIG_URL, { fields: { revert: "cores" } }],
      ]);
    });
  });

  // A read without manage:vm has no digest; the queue is still read and shown.
  it("shows a queued change on a config read that has no digest", async () => {
    const pendingURL = `/api/v1/clusters/${CLUSTER}/vms/${VM}/pending`;
    serverConfig = { ...vmConfig(), cores: 4 };
    delete serverConfig["digest"];
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === pendingURL
          ? [{ key: "cores", value: "2", pending: "4" }]
          : path === STORAGE_URL
            ? [imageStorage]
            : [],
      ),
    );
    renderWithProviders(<HardwarePanel {...props} vmStatus="running" />);

    expect(await screen.findByText("cores: 2 → 4")).toBeInTheDocument();
  });

  // A move rewrites only the current drive, so the queued value would bring the
  // old volume back at the next start: Proxmox holds Move and Resize there.
  it("holds Move and Resize on a disk with a queued change, and on no other", async () => {
    const pendingURL = `/api/v1/clusters/${CLUSTER}/vms/${VM}/pending`;
    const next = "store01:vm-101-disk-0,cache=writeback,size=32G";
    serverConfig = {
      ...vmConfig(),
      scsi0: next,
      scsi1: "store01:vm-101-disk-1,size=8G",
    };
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === STORAGE_URL
          ? [imageStorage]
          : path === pendingURL
            ? [
                {
                  key: "scsi0",
                  value: "store01:vm-101-disk-0,size=32G",
                  pending: next,
                },
              ]
            : [],
      ),
    );
    renderWithProviders(<HardwarePanel {...props} vmStatus="running" />);

    expect(
      await screen.findByText("Applies at next start"),
    ).toBeInTheDocument();
    // What runs now is shown in the row, not only in a hover title.
    expect(
      within(diskRow("scsi0")).getByText("Now: store01:vm-101-disk-0,size=32G"),
    ).toBeInTheDocument();
    expect(
      within(diskRow("scsi0")).getByRole("button", { name: "Move" }),
    ).toBeDisabled();
    expect(control(diskCard("scsi0"), "Resize to")).toBeDisabled();
    expect(
      within(diskRow("scsi1")).getByRole("button", { name: "Move" }),
    ).toBeEnabled();
  });
});

// An unused disk could only be deleted; Proxmox's Hardware tab attaches it
// again on a bus, with the options a new disk starts from.
describe("HardwarePanel unused disk attach", () => {
  it("attaches an unused disk on the next free SCSI slot on Save", async () => {
    mockedPut.mockResolvedValue({ status: "ok" });
    renderWithProviders(<HardwarePanel {...props} />);

    await user.click(
      await screen.findByRole("button", { name: "Attach unused0" }),
    );
    await user.click(screen.getByRole("button", { name: "Attach" }));
    expect(screen.getByText("Attached as scsi1 on save")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(mockedPut.mock.calls).toEqual([
        [CONFIG_URL, { fields: { scsi1: UNUSED_VOLUME, digest: DIGEST } }],
      ]);
    });
  });
});

// Proxmox offers vm-state volumes for the saved state, and a vm-vol-only store
// is refused for them (storage_excludes_vmstate).
describe("HardwarePanel VM state storage", () => {
  it("lists a vm-state store and not a vm-vol one", async () => {
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === STORAGE_URL
          ? [
              { ...imageStorage, storage: "store04", content: "vm-state" },
              { ...imageStorage, storage: "store05", content: "vm-vol" },
            ]
          : [],
      ),
    );
    await renderPanel(nicVM());
    await user.click(screen.getByText("Advanced options"));
    const select = control(document.body, "VM state storage");
    await within(select).findByText("store04 (lvmthin)");
    expect(within(select).queryByText("store05 (lvmthin)")).toBeNull();
  });
});
