import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { ProtectedRoute } from "@/components/auth/ProtectedRoute";
import { clearTokens } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { queryClient } from "@/lib/query-client";
import {
  ADMIN,
  authResponse,
  deferred,
  flush,
  installFakeServer,
  json,
  VIEWER,
  type FakeServer,
} from "@/test/fake-server";
import { emptyPerSessionStores } from "@/test/per-session-stores";
import { renderWithProviders } from "@/test/test-utils";
import { makeStorage } from "@/test/storage.fixtures";
import type { User } from "@/types/api";
import { useAuthStore } from "@/stores/auth-store";
import type { CreateVMRequest } from "../types/vm";
import { CreateVMDialog } from "./CreateVMDialog";

/**
 * Once the task that creates a VM has finished, the dialog looks for the new VM
 * and navigates to its page. That look is a request, and what it finds is
 * acted on whenever it is answered — the dialog is gone with a sign-out, the
 * request is not. A navigation made then goes through whichever session is
 * current, to a page that belongs to the one that ended.
 */

const CLUSTER = "cluster01";
const VM_PAGE = `/inventory/vm/${CLUSTER}/guest-01`;
const UPID =
  "UPID:pve-01:00000001:00000002:00000003:qmcreate:101:admin@example.com:";
const LIST = `GET /api/v1/clusters/${CLUSTER}/vms`;
const CREATE = `POST /api/v1/clusters/${CLUSTER}/vms`;
const TASK = `GET ${apiPath`/api/v1/clusters/${CLUSTER}/tasks/${UPID}`}`;
const STORAGE = `GET /api/v1/clusters/${CLUSTER}/storage`;
const MACHINES = `GET /api/v1/clusters/${CLUSTER}/nodes/pve-01/machine-types`;
// pve-01's +pve machines, in the text order of a qemu-server before 9.0.17
// (fix #6648): Proxmox's own list put 9.2+pve1 first too.
const MACHINE_LIST = [
  { id: "pc-q35-9.2+pve1", type: "q35", version: "9.2+pve1" },
  { id: "pc-q35-11.0+pve2", type: "q35", version: "11.0+pve2" },
  { id: "pc-q35-10.0+pve1", type: "q35", version: "10.0+pve1" },
];
// A thin LVM store of pve-01's own (node-01), as storage_pools holds it.
const THIN = makeStorage({
  storage: "store01",
  type: "lvmthin",
  content: "images,rootdir",
  node_id: "node-01",
});

const VM = {
  id: "guest-01",
  cluster_id: CLUSTER,
  node_id: "node-01",
  vmid: 101,
  name: "linux01",
  type: "qemu",
  status: "stopped",
  cpu_count: 2,
  mem_total: 2147483648,
};

let server: FakeServer;
/** What the VM list answers: without the VM, held back, or with it. */
let listPhase: "without" | "held" | "with";
let heldLists: ReturnType<typeof deferred<Response>>[];
let onOpenChange: ReturnType<typeof vi.fn<(open: boolean) => void>>;
/** Every path the router has been at, in order. */
let visited: string[];

async function signInAs(user: User) {
  server.routes["POST /api/v1/auth/login"] = () => json(authResponse(user));
  await act(async () => {
    await useAuthStore
      .getState()
      .login({ email: user.email, password: "example-password" });
  });
}

/** Walks the wizard to the end, presses Create VM and waits for the poll to begin. */
async function createsTheVM({
  awaitSearch = true,
  folder = null as { id: string; name: string } | null,
} = {}) {
  const router = createMemoryRouter(
    [
      { path: "/login", element: <p>login page</p> },
      {
        element: <ProtectedRoute />,
        children: [
          {
            path: "/",
            element: (
              <CreateVMDialog
                open
                onOpenChange={onOpenChange}
                clusterId={CLUSTER}
                folder={folder}
              />
            ),
          },
          { path: "/inventory/vm/:clusterId/:vmId", element: <p>vm page</p> },
        ],
      },
    ],
    { initialEntries: ["/"] },
  );
  router.subscribe((state) => {
    visited.push(state.location.pathname);
  });
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );

  const user = userEvent.setup();
  await screen.findByRole("option", { name: /pve-01/ });
  await user.selectOptions(screen.getByLabelText("Node"), ["pve-01"]);
  // The VM the list answers with is 101, not the VMID the dialog suggests.
  fireEvent.change(screen.getByRole("spinbutton"), {
    target: { value: "101" },
  });
  for (let step = 0; step < 8; step++) {
    await user.click(screen.getByRole("button", { name: "Next" }));
  }
  listPhase = "held"; // from here on, every look at the VM list is held back
  await user.click(screen.getByRole("button", { name: "Create VM" }));
  await waitFor(() => {
    expect(server.times(TASK)).toBeGreaterThan(0);
  });
  if (!awaitSearch) return router;
  await waitFor(() => {
    expect(heldLists.length).toBeGreaterThan(0);
  });
  return router;
}

/** The server answers every look at the list that was held back. */
async function theListAnswers() {
  listPhase = "with";
  for (const held of heldLists) held.resolve(json({ items: [VM], total: 1 }));
  await flush();
  await flush();
}

beforeEach(() => {
  localStorage.clear();
  clearTokens();
  queryClient.clear();
  emptyPerSessionStores();
  useAuthStore.setState({
    user: null,
    permissions: [],
    isAuthenticated: false,
    isLoading: false,
    isInitialized: true,
    totpPending: false,
    totpPendingToken: null,
    isLoggingOut: false,
    signedOutByUser: false,
  });
  server = installFakeServer();
  server.routes["POST /api/v1/auth/logout"] = () =>
    new Response(null, { status: 204 });
  server.routes["POST /api/v1/auth/refresh"] = () => json({}, 401);
  listPhase = "without";
  heldLists = [];
  visited = [];
  onOpenChange = vi.fn<(open: boolean) => void>();
  server.routes[`GET /api/v1/clusters/${CLUSTER}/nodes`] = () =>
    json({
      items: [
        {
          id: "node-01",
          cluster_id: CLUSTER,
          name: "pve-01",
          status: "online",
          cpu_count: 8,
          mem_total: 8589934592,
        },
      ],
      total: 1,
    });
  server.routes[LIST] = () => {
    if (listPhase === "held") {
      const held = deferred<Response>();
      heldLists.push(held);
      return held.promise;
    }
    return listPhase === "with"
      ? json({ items: [VM], total: 1 })
      : json({ items: [], total: 0 });
  };
  server.routes[CREATE] = () => json({ upid: UPID });
  server.routes[TASK] = () =>
    json({ upid: UPID, status: "stopped", exit_status: "OK" });
  server.routes[STORAGE] = () => json({ items: [THIN], total: 1 });
});

afterEach(() => {
  vi.unstubAllGlobals();
  clearTokens();
  queryClient.clear();
  localStorage.clear();
  emptyPerSessionStores();
});

describe("CreateVMDialog, looking for the VM it created", () => {
  // A failed create looked for the VM anyway and closed itself after 30 s,
  // taking Proxmox's message with it.
  it("stays open on the banner when the task fails", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      server.routes[TASK] = () =>
        json({
          upid: UPID,
          status: "stopped",
          exit_status: "unable to create VM",
        });
      await signInAs(ADMIN);
      await createsTheVM({ awaitSearch: false });
      expect(
        await screen.findByText("Task failed: unable to create VM"),
      ).toBeInTheDocument();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(31_000);
      });
      expect(onOpenChange).not.toHaveBeenCalled();
      expect(
        screen.getByText("Task failed: unable to create VM"),
      ).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not navigate to the VM when the session that created it has ended", async () => {
    await signInAs(ADMIN);
    await createsTheVM();

    // The session ends while the look at the list is out; the dialog goes with it.
    await act(async () => {
      await useAuthStore.getState().logout();
    });
    await signInAs(VIEWER);
    await theListAnswers();

    expect(visited.filter((path) => path.startsWith("/inventory"))).toEqual([]);
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  // A search left over from the last create acted on the next one: it wiped
  // the wizard being filled in and went to the earlier VM.
  it("leaves the next VM alone when the last create's search answers after a close", async () => {
    await signInAs(ADMIN);
    await createsTheVM();
    await userEvent
      .setup()
      .click(screen.getByRole("button", { name: "Close" }));
    fireEvent.change(await screen.findByLabelText("Name"), {
      target: { value: "linux02" },
    });
    await theListAnswers();

    expect(screen.getByLabelText("Name")).toHaveValue("linux02");
    expect(visited.filter((path) => path.startsWith("/inventory"))).toEqual([]);
  });

  // Opened from a folder's menu, it files the VM it finds into that folder.
  it("files the VM into the folder it was opened from", async () => {
    const filed: unknown[] = [];
    server.routes[`PUT /api/v1/clusters/${CLUSTER}/vms/guest-01/folder`] = (
      init,
    ) => {
      filed.push(
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
      );
      return new Response(null, { status: 204 });
    };
    await signInAs(ADMIN);
    await createsTheVM({ folder: { id: "f1", name: "folder01" } });
    await theListAnswers();

    await waitFor(() => {
      expect(filed).toEqual([{ folder_id: "f1" }]);
    });
  });

  it("control: navigates to the VM, and closes, when the session goes on", async () => {
    await signInAs(ADMIN);
    const router = await createsTheVM();

    await theListAnswers();

    await waitFor(() => {
      expect(router.state.location.pathname).toBe(VM_PAGE);
    });
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });
});

// The server refuses a create's start without execute:vm (403), so the tick is
// offered only to a holder, and says why to anyone else.
describe("CreateVMDialog, Start after creation", () => {
  it.each([
    [["manage:vm"], false],
    [["manage:vm", "execute:vm"], true],
  ])("with %j is offered: %s", async (permissions, offered) => {
    const { next } = await openFilledIn(permissions);
    for (let step = 0; step < 8; step++) await next();

    const tick = screen.getByRole("checkbox", { name: "Start after creation" });
    if (offered) expect(tick).toBeEnabled();
    else expect(tick).toBeDisabled();
    expect(screen.queryByText(/needs the execute:vm permission/) === null).toBe(
      offered,
    );
  });
});

/** Renders the dialog for a holder of `permissions` with General filled in. */
async function openFilledIn(permissions = ["manage:vm"]) {
  useAuthStore.setState({ permissions });
  renderWithProviders(
    <CreateVMDialog open onOpenChange={onOpenChange} clusterId={CLUSTER} />,
  );
  const user = userEvent.setup();
  await screen.findByRole("option", { name: /pve-01/ });
  await user.selectOptions(screen.getByLabelText("Node"), ["pve-01"]);
  fireEvent.change(screen.getByRole("spinbutton"), {
    target: { value: "101" },
  });
  const next = () => user.click(screen.getByRole("button", { name: "Next" }));
  return { user, next };
}

/** Records the body of the create request. */
function captureCreate() {
  const sent: { body?: CreateVMRequest } = {};
  server.routes[CREATE] = (init) => {
    sent.body = JSON.parse(
      typeof init?.body === "string" ? init.body : "{}",
    ) as CreateVMRequest;
    return json({ upid: UPID });
  };
  return sent;
}

// Left out, a file store made the disk raw whatever the dialog said; sent to
// thin LVM, the EFI disk's fixed qcow2 was refused, so a UEFI VM was never made.
describe("CreateVMDialog, disk formats", () => {
  it("sends each disk's format as its store takes it", async () => {
    const sent = captureCreate();
    server.routes[STORAGE] = () =>
      json({
        items: [
          THIN,
          {
            storage: "store02",
            type: "nfs",
            content: "images",
            active: true,
            enabled: true,
            shared: true,
          },
        ],
        total: 2,
      });
    const { user, next } = await openFilledIn();
    await next(); // OS
    await next(); // System
    await user.selectOptions(screen.getByLabelText("BIOS"), ["ovmf"]);
    await screen.findByRole("option", { name: "store01" });
    await user.selectOptions(screen.getByLabelText("EFI disk storage"), [
      "store01",
    ]);
    await next(); // Disks
    await user.selectOptions(screen.getByLabelText("Storage"), ["store02"]);
    for (let step = 0; step < 5; step++) await next();
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.scsi0).toMatch(/^store02:32,format=qcow2(,|$)/);
    expect(sent.body?.efidisk0).toBe(
      "store01:1,efitype=4m,pre-enrolled-keys=1",
    );
  });

  // The wizard's TPM state took no format; Proxmox's takes the one picked on
  // a file store (pve-manager 9.0.13; a node's version not known offers it).
  it("sends the TPM state in the format picked", async () => {
    const sent = captureCreate();
    server.routes[STORAGE] = () =>
      json({
        items: [
          THIN,
          {
            storage: "store02",
            type: "nfs",
            content: "images",
            active: true,
            enabled: true,
            shared: true,
          },
        ],
        total: 2,
      });
    const { user, next } = await openFilledIn();
    await next(); // OS
    await next(); // System
    await user.click(screen.getByLabelText("Add TPM"));
    await user.selectOptions(await screen.findByLabelText("TPM storage"), [
      "store02",
    ]);
    await user.selectOptions(screen.getByLabelText("TPM format"), ["raw"]);
    for (let step = 0; step < 6; step++) await next();
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.tpmstate0).toBe("store02:1,format=raw,version=v2.0");
  });

  // A thick LVM store picks the format itself (qcow2 with a volume chain on
  // Proxmox VE 9), which the dialog showed as raw.
  it("shows a thick LVM store's format as the store's own and sends none", async () => {
    const sent = captureCreate();
    server.routes[STORAGE] = () =>
      json({ items: [{ ...THIN, storage: "store03", type: "lvm" }], total: 1 });
    const { user, next } = await openFilledIn();
    for (let step = 0; step < 3; step++) await next(); // OS, System, Disks
    expect(await screen.findByDisplayValue(/^The store's own/)).toBeDisabled();
    for (let step = 0; step < 5; step++) await next();
    expect(screen.getByText(/\(the store's format\)/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.scsi0).toMatch(/^store03:32(,|$)/);
    expect(sent.body?.scsi0).not.toContain("format=");
  });
  // A thick LVM store that keeps snapshots as a volume chain takes qcow2:
  // the node says so (formats=1), which the store's type could not.
  it("offers the formats the node reports for a store, and sends the one picked", async () => {
    const sent = captureCreate();
    server.routes[STORAGE] = () =>
      json({ items: [{ ...THIN, storage: "store03", type: "lvm" }], total: 1 });
    server.routes[
      `GET /api/v1/clusters/${CLUSTER}/nodes/pve-01/storage?content=images&format=1`
    ] = () =>
      json({
        items: [
          {
            storage: "store03",
            type: "lvm",
            content: "images",
            enabled: true,
            active: true,
            shared: false,
            total: 0,
            used: 0,
            avail: 0,
            formats: { supported: ["raw", "qcow2"], default: "raw" },
          },
        ],
        total: 1,
      });
    const { user, next } = await openFilledIn();
    for (let step = 0; step < 3; step++) await next(); // OS, System, Disks
    const format = await screen.findByLabelText("Format");
    await waitFor(() => {
      expect(format).toBeEnabled();
    });
    await user.selectOptions(format, ["qcow2"]);
    for (let step = 0; step < 5; step++) await next();
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.scsi0).toMatch(/^store03:32,format=qcow2(,|$)/);
  });
});

// Proxmox unescapes sshkeys once and refuses "+" for a space, so the dialog
// sends it urlencoded the way Proxmox's own GUI does.
describe("CreateVMDialog, SSH keys", () => {
  it("sends the keys urlencoded", async () => {
    const sent = captureCreate();
    const { user, next } = await openFilledIn();
    for (let step = 0; step < 7; step++) await next(); // up to Cloud-init
    fireEvent.change(screen.getByLabelText("SSH public keys"), {
      target: { value: "ssh-ed25519 AAAA user@example.com" },
    });
    await next();
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.sshkeys).toBe("ssh-ed25519%20AAAA%20user%40example.com");
  });
});

// A disk or EFI disk left on "Default" was not sent at all, so the VM was made
// without it.
describe("CreateVMDialog, stores left unset", () => {
  it("sends a disk and an EFI disk left unset on the node's first image store", async () => {
    // store00 sorts first but is another node's: Proxmox would refuse it.
    server.routes[STORAGE] = () =>
      json({
        items: [{ ...THIN, storage: "store00", node_id: "node-02" }, THIN],
        total: 2,
      });
    const sent = captureCreate();
    const { user, next } = await openFilledIn();
    await next(); // OS
    await next(); // System
    await user.selectOptions(screen.getByLabelText("BIOS"), ["ovmf"]);
    for (let step = 0; step < 6; step++) await next();
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.scsi0).toMatch(/^store01:32(,|$)/);
    expect(sent.body?.efidisk0).toMatch(/^store01:1,/);
  });

  // IDE takes no iothread: every Windows VM made without the VirtIO ISO (IDE,
  // IO thread on by default) was refused ("not defined in schema").
  it("sends an IDE disk without the IO thread it cannot take", async () => {
    const sent = captureCreate();
    const { user, next } = await openFilledIn();
    await next(); // OS
    await user.selectOptions(screen.getByLabelText("OS type"), ["l24"]);
    for (let step = 0; step < 7; step++) await next();
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.extra?.["ide0"]).toBe("store01:32");
  });

  // 09.10: the wizard's disks take Proxmox's options, on its create
  // defaults: Backup on, and IO thread on the l26 default controller.
  it("sends a disk with Backup unticked as backup=0, with IO thread on the OS's controller", async () => {
    const sent = captureCreate();
    const { user, next } = await openFilledIn();
    for (let step = 0; step < 3; step++) await next(); // OS, System, Disks
    await user.click(screen.getByLabelText("Backup"));
    for (let step = 0; step < 5; step++) await next();
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.scsihw).toBe("virtio-scsi-single");
    expect(sent.body?.scsi0).toBe("store01:32,iothread=1,backup=0");
  });

  // A disk added back after the last was removed took SCSI whatever the OS.
  it("gives a disk added after the last was removed the OS's bus", async () => {
    const { user, next } = await openFilledIn();
    await next(); // OS
    await user.selectOptions(screen.getByLabelText("OS type"), ["l24"]);
    await next(); // System
    await next(); // Disks
    await user.click(screen.getByRole("button", { name: "Remove disk 1" }));
    await user.click(screen.getByRole("button", { name: /Add disk/ }));

    expect(screen.getByLabelText<HTMLSelectElement>("Bus type").value).toBe(
      "ide",
    );
  });

  // Proxmox's disk picker asks for vm-vol; a store limited to it is offered.
  it("lists a store whose content is vm-vol only", async () => {
    server.routes[STORAGE] = () =>
      json({
        items: [{ ...THIN, storage: "store03", content: "vm-vol" }],
        total: 1,
      });
    const { next } = await openFilledIn();
    await next(); // OS
    await next(); // System
    await next(); // Disks
    expect(
      await screen.findByRole("option", { name: "store03" }),
    ).toBeInTheDocument();
  });

  it("holds the wizard at Disks while no store holds images, and says why, until the disk is removed", async () => {
    server.routes[STORAGE] = () => json({ items: [], total: 0 });
    const { user, next } = await openFilledIn();
    await next(); // OS
    await next(); // System
    await next(); // Disks

    expect(screen.getByLabelText("Storage")).toBeInTheDocument();
    expect(screen.getByText(/No storage for disk images/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
    expect(screen.getByRole("button", { name: /^Review/ })).toBeDisabled();

    // A VM without a disk is a choice of its own.
    await user.click(screen.getByRole("button", { name: "Remove disk 1" }));
    expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();
  });
});

describe("CreateVMDialog, machine", () => {
  beforeEach(() => {
    server.routes[MACHINES] = () => json({ items: MACHINE_LIST, total: 3 });
  });

  // Sorted as text, 9.2+pve1 was recommended over 11.0+pve2.
  it("lists the node's machines newest first, named by their versions", async () => {
    const { next } = await openFilledIn();
    await next(); // OS
    await next(); // System

    const machine = screen.getByLabelText("Machine type");
    await waitFor(() => {
      expect(
        within(machine)
          .getAllByRole("option")
          .map((o) => o.textContent),
      ).toEqual([
        "Default (i440fx)",
        "q35",
        "q35 11.0+pve2",
        "q35 10.0+pve1",
        "q35 9.2+pve1",
      ]);
    });
  });

  // The wizard pinned the newest q35 +pve machine for every OS. Proxmox's
  // leaves Linux at Default, sends q35 for Windows 11 (qemu-server pins it),
  // keeps the machine for OVMF, and gives w2k its own default controller,
  // lsi, which the API would send as virtio-scsi-pci.
  it.each<
    [string, { os?: string; bios?: string }, keyof CreateVMRequest, unknown]
  >([
    ["Linux sends no machine", {}, "machine", undefined],
    ["Windows 11 sends q35", { os: "win11" }, "machine", "q35"],
    ["Windows 11 sends 4096 MiB", { os: "win11" }, "memory", 4096],
    ["Linux sends 2048 MiB", {}, "memory", 2048],
    [
      "OVMF leaves the machine at Default",
      { bios: "ovmf" },
      "machine",
      undefined,
    ],
    ["Windows 2000 sends the lsi controller", { os: "w2k" }, "scsihw", "lsi"],
  ])("%s", async (_name, pick, key, want) => {
    const sent = captureCreate();
    const { user, next } = await openFilledIn();
    await next(); // OS
    if (pick.os) {
      await user.selectOptions(screen.getByLabelText("OS type"), [pick.os]);
    }
    await next(); // System
    await screen.findByRole("option", { name: /^q35 11\.0\+pve2/ });
    if (pick.bios) {
      await user.selectOptions(screen.getByLabelText("BIOS"), [pick.bios]);
    }
    for (let step = 0; step < 6; step++) await next();
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.[key]).toBe(want);
  });

  // Proxmox sets the wizard's memory once; a later OS change leaves a value
  // the user typed.
  it("keeps a typed memory when the OS is changed from Review", async () => {
    const sent = captureCreate();
    const { user, next } = await openFilledIn();
    for (let step = 0; step < 5; step++) await next(); // to Memory
    fireEvent.change(screen.getByLabelText("Memory (MiB)"), {
      target: { value: "8192" },
    });
    for (let step = 0; step < 3; step++) await next(); // to Review
    await user.click(screen.getByRole("button", { name: "Edit OS" }));
    await user.selectOptions(screen.getByLabelText("OS type"), ["win11"]);
    for (let step = 0; step < 7; step++) await next();
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.memory).toBe(8192);
  });
});

/** The wizard's steps after General, in order. */
const LATER_STEPS = [
  "os",
  "system",
  "disks",
  "cpu",
  "memory",
  "network",
  "cloudinit",
  "confirm",
] as const;

/** Sets the number field labelled `label`, as typed. */
function setNumber(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

// The wizard had none of Proxmox's Graphic card, Pre-Enroll keys, TPM
// version, VCPUs, CPU limit and units, Shares, Allow KSM or No network device
// (SystemEdit, HDEfi, HDTPM, ProcessorEdit, MemoryEdit, NetworkEdit).
describe("CreateVMDialog, Proxmox's other fields", () => {
  it.each<
    [
      string,
      (typeof LATER_STEPS)[number],
      (user: ReturnType<typeof userEvent.setup>) => Promise<void> | void,
      (body: CreateVMRequest) => void,
    ]
  >([
    [
      "a Graphic card is sent",
      "system",
      (user) =>
        user.selectOptions(screen.getByLabelText("Graphic card"), ["std"]),
      (body) => {
        expect(body.vga).toBe("std");
      },
    ],
    [
      "an EFI disk without Pre-Enroll keys enrolls none",
      "system",
      async (user) => {
        await user.selectOptions(screen.getByLabelText("BIOS"), ["ovmf"]);
        await user.click(screen.getByLabelText("Pre-Enroll keys"));
      },
      (body) => {
        expect(body.efidisk0).toBe("store01:1,efitype=4m");
      },
    ],
    [
      "a TPM takes the version picked",
      "system",
      async (user) => {
        await user.click(screen.getByLabelText("Add TPM"));
        await user.selectOptions(screen.getByLabelText("TPM version"), [
          "v1.2",
        ]);
      },
      (body) => {
        expect(body.tpmstate0).toBe("store01:1,version=v1.2");
      },
    ],
    [
      "VCPUs, CPU limit and CPU units are sent",
      "cpu",
      () => {
        setNumber("VCPUs", "1");
        setNumber("CPU limit", "1.5");
        setNumber("CPU units", "200");
      },
      (body) => {
        expect(body.extra).toMatchObject({
          vcpus: "1",
          cpulimit: "1.5",
          cpuunits: "200",
        });
      },
    ],
    [
      "Shares go beside a minimum below the memory",
      "memory",
      () => {
        setNumber("Minimum memory (MiB)", "1024");
        setNumber("Shares", "500");
      },
      (body) => {
        expect(body.extra?.["shares"]).toBe("500");
      },
    ],
    [
      "Allow KSM unticked is sent as 0",
      "memory",
      (user) => user.click(screen.getByLabelText("Allow KSM")),
      (body) => {
        expect(body.extra?.["allow-ksm"]).toBe("0");
      },
    ],
    [
      "No network device sends no NIC and boots from none",
      "network",
      (user) => user.click(screen.getByLabelText("No network device")),
      (body) => {
        expect(body.net0).toBeUndefined();
        expect(body.boot).toBe("order=scsi0;ide2");
      },
    ],
  ])("%s", async (_name, at, edit, check) => {
    const sent = captureCreate();
    const { user, next } = await openFilledIn();
    for (const step of LATER_STEPS) {
      await next();
      if (step === at) await edit(user);
    }
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    if (sent.body) check(sent.body);
  });

  // Start order, CPU flags and the cloud-init drive (CreateWizard.js,
  // ProcessorEdit.js, CIDriveEdit.js): the drive goes on the first free bus.
  it("sends the start order, CPU flags and a cloud-init drive", async () => {
    const sent = captureCreate();
    const { user, next } = await openFilledIn();
    setNumber("Start/shutdown order", "3");
    setNumber("Startup delay (s)", "30");
    for (const step of LATER_STEPS) {
      await next();
      if (step === "cpu") {
        await user.selectOptions(screen.getByLabelText("aes CPU flag"), ["on"]);
      }
      if (step === "cloudinit") {
        fireEvent.change(screen.getByLabelText("User"), {
          target: { value: "alice" },
        });
      }
    }
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.cpu).toBe("x86-64-v2-AES,flags=+aes");
    expect(sent.body?.extra).toMatchObject({
      startup: "order=3,up=30",
      ide2: "store01:cloudinit",
    });
  });

  // The OS ISO holds ide2, so the cloud-init drive takes the next bus, ide0.
  it("puts the cloud-init drive on ide0 when an ISO holds ide2", async () => {
    server.routes[STORAGE] = () =>
      json({
        items: [
          THIN,
          makeStorage({
            id: "iso-1",
            storage: "store03",
            content: "iso",
            node_id: "node-01",
          }),
        ],
        total: 2,
      });
    server.routes[`GET /api/v1/clusters/${CLUSTER}/storage/iso-1/content`] =
      () =>
        json({
          items: [
            {
              volid: "store03:iso/os.iso",
              format: "iso",
              size: 1,
              ctime: 1,
              content: "iso",
            },
          ],
          total: 1,
        });
    const sent = captureCreate();
    const { user, next } = await openFilledIn();
    for (const step of LATER_STEPS) {
      await next();
      if (step === "os") {
        await user.selectOptions(screen.getByLabelText("ISO storage"), [
          "iso-1",
        ]);
        await user.selectOptions(await screen.findByLabelText("ISO image"), [
          "store03:iso/os.iso",
        ]);
      }
      if (step === "cloudinit") {
        fireEvent.change(screen.getByLabelText("User"), {
          target: { value: "alice" },
        });
      }
    }
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(sent.body).toBeDefined();
    });
    expect(sent.body?.ide2).toBe("store03:iso/os.iso,media=cdrom");
    expect(sent.body?.extra?.["ide0"]).toBe("store01:cloudinit");
  });

  // A token may set allow-ksm from 9.1 (qemu-server 9.0.30); an older
  // cluster refuses the whole create, so it is not offered there.
  it.each([
    ["9.0", false],
    ["9.1", true],
  ])("on Proxmox VE %s offers Allow KSM: %s", async (release, offered) => {
    server.routes[`GET /api/v1/clusters/${CLUSTER}`] = () =>
      json({ id: CLUSTER, name: "cluster01", pve_version: release });
    const { next } = await openFilledIn();
    for (let step = 0; step < 5; step++) await next(); // up to Memory

    await waitFor(() => {
      expect(screen.queryByLabelText("Allow KSM") !== null).toBe(offered);
    });
  });
});

describe("CreateVMDialog, reopened and on its node", () => {
  // The dialog is mounted once, in AppShell: closed after a create without a
  // reset, it reopened on that task and went to the same VM again.
  it("starts afresh after a create it has navigated away from", async () => {
    const { user, next } = await openFilledIn();
    for (let step = 0; step < 8; step++) await next();
    listPhase = "with";
    await user.click(screen.getByRole("button", { name: "Create VM" }));

    await waitFor(() => {
      expect(onOpenChange).toHaveBeenCalledWith(false);
    });
    expect(await screen.findByLabelText("Node")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Create VM" })).toBeNull();
  });

  // An ISO listed from another node's own store is not there at create.
  it("offers only the ISO stores the chosen node has", async () => {
    server.routes[STORAGE] = () =>
      json({
        items: [
          THIN,
          makeStorage({
            id: "iso-n2",
            storage: "store04",
            content: "iso",
            node_id: "node-02",
          }),
          makeStorage({
            id: "iso-sh",
            storage: "store03",
            content: "iso",
            shared: true,
            node_id: "node-02",
          }),
        ],
        total: 3,
      });
    const { next } = await openFilledIn();
    await next(); // OS

    const isoStores = within(screen.getByLabelText("ISO storage"))
      .getAllByRole("option")
      .map((o) => o.textContent);
    expect(isoStores).toContain("store03");
    expect(isoStores).not.toContain("store04");
  });
});
