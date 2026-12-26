import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { act, screen, waitFor } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import type { QueryClient } from "@tanstack/react-query";
import { renderWithProviders } from "@/test/test-utils";
import { createAppQueryClient } from "@/test/app-query-client";
import { deferred } from "@/test/fake-server";
import { fill, setupUser } from "@/test/user";
import { makeNode } from "@/test/cluster.fixtures";
import { apiClient } from "@/lib/api-client";
import { useAuthStore } from "@/stores/auth-store";
import { usePBSKeyStore } from "@/stores/pbs-key-store";
import { AddStorageDialog } from "./AddStorageDialog";
import { SCAN_DEBOUNCE_MS } from "./ScanField";
import { PendingPBSKeyDialog } from "./PendingPBSKey";
import type { StorageWriteResponse } from "../types/storage";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// Not under test, and its injected stylesheet makes every getComputedStyle
// call (role queries, Radix Presence, user-event) match against its rules.
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const mockedList = vi.mocked(apiClient.list);
const mockedPost = vi.mocked(apiClient.post);

// Synthetic key files whose data members are markers.
const GENERATED_KEY =
  '{"kdf":null,"data":"CANARY-generated-key-material","fingerprint":"aa:bb:cc:dd:ee:ff:00:11"}';
const PASTED_KEY =
  '{"kdf":null,"data":"CANARY-pasted-key-material","fingerprint":"11:22:33:44:55:66:77:88"}';

const CREATE_URL = "/api/v1/clusters/c1/storage";

let user: UserEvent;

/** Picks a storage type from the Type select and names the storage, unless id is null. */
async function chooseType(typeLabel: string, id: string | null = "store01") {
  await user.click(screen.getByRole("combobox", { name: "Type" }));
  await user.click(await screen.findByRole("option", { name: typeLabel }));
  if (id !== null) fill(screen.getByLabelText("ID"), id);
}

/**
 * Opens the dialog, beside the app-wide must-save dialog as the app has them,
 * and picks a storage type from the Type select. The QueryClient is returned
 * so a test can look inside its caches.
 */
async function openAdd(typeLabel: string, id: string | null = "store01") {
  const { queryClient } = renderWithProviders(
    <>
      <AddStorageDialog clusterId="c1" />
      <PendingPBSKeyDialog />
    </>,
  );
  await user.click(screen.getByRole("button", { name: "Add storage" }));
  await chooseType(typeLabel, id);
  return queryClient;
}

/** Opens a Select by its label and picks an option. */
async function pick(label: RegExp | string, option: RegExp | string) {
  await user.click(screen.getByRole("combobox", { name: label }));
  await user.click(await screen.findByRole("option", { name: option }));
}

/** Whether any mutation in the cache still holds text in its request or answer. */
function mutationCacheHolds(queryClient: QueryClient, text: string): boolean {
  return queryClient
    .getMutationCache()
    .getAll()
    .some((m) =>
      JSON.stringify([m.state.variables, m.state.data]).includes(text),
    );
}

/**
 * The dialog as the storage tree's context menu drives it: controlled, and
 * reopened by setting open again — which, unlike its own trigger, does not
 * reset the form.
 */
function ControlledAddStorage() {
  const [open, setOpen] = useState(true);
  return (
    <>
      <button
        type="button"
        onClick={() => {
          setOpen(true);
        }}
      >
        Reopen
      </button>
      <AddStorageDialog clusterId="c1" open={open} onOpenChange={setOpen} />
    </>
  );
}

/** Fills the fields a PBS storage requires. */
function fillPBS() {
  fill(screen.getByLabelText(/^Server/), "pbs.example.com");
  fill(screen.getByLabelText(/^Datastore/), "datastore01");
  fill(screen.getByLabelText(/^Username/), "backup@pbs");
  fill(screen.getByLabelText(/^Password/), "not-a-real-password");
}

const PBS_PARAMS = {
  server: "pbs.example.com",
  datastore: "datastore01",
  username: "backup@pbs",
  password: "not-a-real-password",
  content: "backup",
  "prune-backups": "keep-all=1",
};

/** The body of the one POST the dialog sent. */
function sentBody(): unknown {
  expect(mockedPost).toHaveBeenCalledTimes(1);
  const call = mockedPost.mock.calls[0];
  if (!call) throw new Error("no POST was sent");
  expect(call[0]).toBe(CREATE_URL);
  return call[1];
}

beforeEach(() => {
  user = setupUser();
  vi.clearAllMocks();
  usePBSKeyStore.setState({ pending: [] });
  // A generated key is shown only to the user whose save generated it.
  useAuthStore.setState({
    user: {
      id: "user-operator",
      email: "operator@example.com",
      display_name: "Operator",
      role: "user",
    },
    permissions: ["manage:storage"],
    isAuthenticated: true,
  });
  mockedList.mockResolvedValue([]);
  mockedPost.mockResolvedValue({ status: "created", storage: "store01" });
});

// Adding a store takes manage:storage, which the create handler checks; a
// Viewer got the form and a refused create.
it("is not offered without manage:storage", () => {
  useAuthStore.setState({ permissions: ["view:storage"] });
  renderWithProviders(<AddStorageDialog clusterId="c1" />);
  expect(screen.queryByRole("button", { name: "Add storage" })).toBeNull();
});

describe("AddStorageDialog — PBS encryption", () => {
  it("defaults to no encryption and sends no key, and offers no saved login for the password", async () => {
    await openAdd("Proxmox Backup Server");
    // Only the storage's credential: the username is an ordinary field.
    expect(screen.getByLabelText(/^Password/)).toHaveAttribute(
      "autocomplete",
      "new-password",
    );
    expect(screen.getByLabelText(/^Username/)).not.toHaveAttribute(
      "autocomplete",
    );
    fillPBS();

    expect(screen.getByRole("radio", { name: "Do not encrypt" })).toBeChecked();
    await user.click(screen.getByRole("button", { name: "Create storage" }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({
      storage: "store01",
      type: "pbs",
      params: PBS_PARAMS,
    });
  });

  it("auto-generate sends autogen and shows the must-save dialog with the key the response carried", async () => {
    mockedPost.mockResolvedValue({
      status: "created",
      storage: "store01",
      generated_encryption_key: GENERATED_KEY,
    });
    await openAdd("Proxmox Backup Server");
    fillPBS();

    await user.click(
      screen.getByRole("radio", { name: "Auto-generate a key" }),
    );
    await user.click(screen.getByRole("button", { name: "Create storage" }));

    const dialog = await screen.findByRole("alertdialog");
    expect(sentBody()).toEqual({
      storage: "store01",
      type: "pbs",
      params: { ...PBS_PARAMS, "encryption-key": "autogen" },
    });
    expect(dialog).toHaveTextContent("store01");
    expect(screen.getByLabelText("Encryption key")).toHaveValue(GENERATED_KEY);
    expect(screen.getByRole("button", { name: "Done" })).toBeDisabled();
  });

  it("a pasted key is sent as it is, shows no must-save dialog, and leaves no copy in the mutation cache", async () => {
    // Proxmox echoes a supplied key back; that is not a key to save.
    mockedPost.mockResolvedValue({
      status: "created",
      storage: "store01",
      generated_encryption_key: PASTED_KEY,
    });
    const queryClient = await openAdd("Proxmox Backup Server");
    fillPBS();
    // The positive control: the key really did pass through the cache, so
    // its absence afterwards is not merely a cache that never saw it.
    let cacheSawKey = false;
    const unsubscribe = queryClient.getMutationCache().subscribe(() => {
      if (mutationCacheHolds(queryClient, "CANARY-pasted-key-material")) {
        cacheSawKey = true;
      }
    });

    await user.click(
      screen.getByRole("radio", { name: "Use an existing key" }),
    );
    expect(
      screen.getByRole("button", { name: "Create storage" }),
    ).toBeDisabled();
    fill(screen.getByLabelText("Key"), PASTED_KEY);
    await user.click(screen.getByRole("button", { name: "Create storage" }));

    await waitFor(() => {
      expect(
        screen.queryByRole("button", { name: "Create storage" }),
      ).toBeNull();
    });
    expect(sentBody()).toEqual({
      storage: "store01",
      type: "pbs",
      params: { ...PBS_PARAMS, "encryption-key": PASTED_KEY },
    });
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(usePBSKeyStore.getState().pending).toEqual([]);
    await waitFor(() => {
      expect(
        mutationCacheHolds(queryClient, "CANARY-pasted-key-material"),
      ).toBe(false);
    });
    unsubscribe();
    expect(cacheSawKey).toBe(true);
  });

  // Closing resets the mutation the dialog observes, so a key delivered by the
  // mutate call's own callback would be lost here; the hook's callback runs
  // from the mutation itself.
  it.each([
    ["Escape", () => user.keyboard("{Escape}")],
    [
      "Cancel",
      () => user.click(screen.getByRole("button", { name: "Cancel" })),
    ],
  ])(
    "hands over the key even when the dialog was closed with %s before the answer came",
    async (_, close) => {
      const answer = deferred<StorageWriteResponse>();
      mockedPost.mockReturnValue(answer.promise);
      await openAdd("Proxmox Backup Server");
      fillPBS();
      await user.click(
        screen.getByRole("radio", { name: "Auto-generate a key" }),
      );
      await user.click(screen.getByRole("button", { name: "Create storage" }));
      await waitFor(() => {
        expect(mockedPost).toHaveBeenCalled();
      });

      await close();
      expect(screen.queryByRole("dialog")).toBeNull();

      answer.resolve({
        status: "created",
        storage: "store01",
        generated_encryption_key: GENERATED_KEY,
      });

      await screen.findByRole("alertdialog");
      expect(screen.getByLabelText("Encryption key")).toHaveValue(
        GENERATED_KEY,
      );
    },
  );

  it("drops a pasted key and a typed password when the dialog closes, even where reopening keeps the form", async () => {
    renderWithProviders(<ControlledAddStorage />);
    await chooseType("Proxmox Backup Server");

    // Once closed with Escape, which goes through the dialog's onOpenChange,
    // and once with Cancel, which does not.
    for (const close of ["Escape", "Cancel"]) {
      fill(screen.getByLabelText(/^Password/), "not-a-real-password");
      await user.click(
        screen.getByRole("radio", { name: "Use an existing key" }),
      );
      fill(screen.getByLabelText("Key"), PASTED_KEY);

      if (close === "Escape") await user.keyboard("{Escape}");
      else await user.click(screen.getByRole("button", { name: "Cancel" }));
      await user.click(screen.getByRole("button", { name: "Reopen" }));

      // The form itself came back — the storage id is still there — but the
      // key did not.
      expect(await screen.findByLabelText("ID")).toHaveValue("store01");
      expect(
        screen.getByRole("radio", { name: "Do not encrypt" }),
      ).toBeChecked();
      expect(screen.queryByLabelText("Key")).toBeNull();
      expect(screen.queryByDisplayValue(PASTED_KEY)).toBeNull();
      expect(screen.getByLabelText(/^Password/)).toHaveValue("");
    }
  });
});

describe("AddStorageDialog — Ceph keyring", () => {
  it("asks for a keyring only for an external cluster, and sends its contents", async () => {
    await openAdd("RBD (Ceph)");

    expect(screen.queryByLabelText(/^Keyring/)).toBeNull();
    fill(screen.getByLabelText("Monitor hosts"), "192.0.2.11,192.0.2.12");
    const keyring = screen.getByLabelText(/^Keyring/);
    expect(keyring.tagName).toBe("TEXTAREA");
    // Required once shown, as the Proxmox GUI has it.
    expect(
      screen.getByRole("button", { name: "Create storage" }),
    ).toBeDisabled();
    fill(keyring, "[client.admin]\n\tkey = CANARY-keyring-contents\n");
    await user.click(screen.getByRole("button", { name: "Create storage" }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({
      storage: "store01",
      type: "rbd",
      params: {
        monhost: "192.0.2.11,192.0.2.12",
        keyring: "[client.admin]\n\tkey = CANARY-keyring-contents\n",
        content: "images",
      },
    });
  });

  it("asks CephFS for the bare secret key, and sends it as keyring", async () => {
    await openAdd("CephFS");

    expect(screen.queryByLabelText(/^Secret key/)).toBeNull();
    fill(screen.getByLabelText("Monitor hosts"), "192.0.2.11");
    const secret = screen.getByLabelText(/^Secret key/);
    expect(secret).toHaveAttribute("type", "password");
    // "off" is ignored on a password field; this keeps the saved Nexara
    // login out of it.
    expect(secret).toHaveAttribute("autocomplete", "new-password");
    expect(
      screen.getByRole("button", { name: "Create storage" }),
    ).toBeDisabled();
    fill(secret, "CANARY-cephfs-secret");
    await user.click(screen.getByRole("button", { name: "Create storage" }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({
      storage: "store01",
      type: "cephfs",
      params: {
        monhost: "192.0.2.11",
        keyring: "CANARY-cephfs-secret",
        content: "backup",
        "prune-backups": "keep-all=1",
      },
    });
  });

  it("does not send a keyring typed before Monitor hosts was cleared", async () => {
    await openAdd("RBD (Ceph)");

    fill(screen.getByLabelText("Monitor hosts"), "192.0.2.11");
    fill(
      screen.getByLabelText(/^Keyring/),
      "[client.admin]\n\tkey = CANARY-keyring-contents\n",
    );
    fill(screen.getByLabelText("Monitor hosts"), "");
    await user.click(screen.getByRole("button", { name: "Create storage" }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({
      storage: "store01",
      type: "rbd",
      params: { monhost: "", content: "images" },
    });
  });
});

describe("AddStorageDialog — a registered PBS server", () => {
  const PAIRS = Array.from({ length: 32 }, () => "AB").join(":");
  const server = (id: string, name: string, clusterId: string) => ({
    id,
    name,
    api_url: `https://${name}.example.com:8443`,
    token_id: "backup@pbs!test",
    tls_fingerprint: PAIRS,
    cluster_id: clusterId,
    created_at: "",
    updated_at: "",
  });

  beforeEach(() => {
    // pbs01 is attached to the cluster the dialog adds to, pbs02 to another.
    const answers: Record<string, unknown[]> = {
      "/api/v1/pbs-servers": [
        server("pbs-1", "pbs01", "c1"),
        server("pbs-2", "pbs02", "c2"),
      ],
      "/api/v1/pbs-servers/pbs-1/datastores": [{ store: "datastore01" }],
      "/api/v1/pbs-servers/pbs-2/datastores": [{ store: "datastore02" }],
      "/api/v1/pbs-servers/pbs-1/datastores/datastore01/namespaces": [
        { ns: "" },
        { ns: "ns01" },
      ],
    };
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(answers[path] ?? []),
    );
  });

  // Handing a server's own token to Proxmox takes manage:pbs, and the server
  // must be attached to this cluster; otherwise the token is typed, and where
  // to connect still comes from the server.
  it.each([
    { permissions: ["manage:pbs"], pick: "pbs01", reuse: true },
    { permissions: [], pick: "pbs01", reuse: false },
    { permissions: ["manage:pbs"], pick: "pbs02", reuse: false },
  ])(
    "permissions $permissions, $pick: its own token is used: $reuse",
    async ({ permissions, pick: name, reuse }) => {
      // Adding a store takes manage:storage; the case is about manage:pbs.
      useAuthStore.setState({
        permissions: ["manage:storage", ...permissions],
      });
      const datastore = name === "pbs01" ? "datastore01" : "datastore02";
      await openAdd("Proxmox Backup Server", null);
      await pick("PBS server", name);
      expect(screen.queryByLabelText(/^Server/)).not.toBeInTheDocument();
      await pick(/^Datastore/, datastore);
      // Backup coverage ties a PBS storage to its datastore by ID.
      expect(screen.getByLabelText("ID")).toHaveValue(datastore);
      if (!reuse) {
        fill(screen.getByLabelText(/^Username/), "backup@pbs!other");
        fill(screen.getByLabelText(/^Password/), "not-a-real-password");
      } else {
        expect(screen.queryByLabelText(/^Username/)).not.toBeInTheDocument();
      }

      await user.click(screen.getByRole("button", { name: "Create storage" }));
      await waitFor(() => {
        expect(mockedPost).toHaveBeenCalled();
      });
      // What each mode sends is pbsSourceRequest's to decide (pbs-source.test.ts).
      const sent = sentBody() as {
        storage: string;
        type: string;
        params: Record<string, string>;
        pbs_server_id?: string;
      };
      expect([sent.storage, sent.type, sent.pbs_server_id]).toEqual([
        datastore,
        "pbs",
        reuse ? "pbs-1" : undefined,
      ]);
      if (reuse) {
        expect(sent.params).toEqual({
          datastore,
          content: "backup",
          "prune-backups": "keep-all=1",
        });
      } else {
        expect(sent.params).toMatchObject({
          server: `${name}.example.com`,
          username: "backup@pbs!other",
        });
      }
    },
  );

  it("gives Proxmox the live fingerprint of a server that is not pinned", async () => {
    useAuthStore.setState({ permissions: ["manage:storage"] });
    const answers: Record<string, unknown[]> = {
      "/api/v1/pbs-servers": [
        { ...server("pbs-1", "pbs01", "c1"), tls_fingerprint: "" },
      ],
      "/api/v1/pbs-servers/pbs-1/datastores": [{ store: "datastore01" }],
    };
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(answers[path] ?? []),
    );
    vi.mocked(apiClient.get).mockResolvedValue({ storage_fingerprint: PAIRS });
    await openAdd("Proxmox Backup Server", null);
    await pick("PBS server", "pbs01");
    await pick(/^Datastore/, "datastore01");
    fill(screen.getByLabelText(/^Username/), "backup@pbs!other");
    fill(screen.getByLabelText(/^Password/), "not-a-real-password");
    await user.click(screen.getByRole("button", { name: "Create storage" }));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toMatchObject({ params: { fingerprint: PAIRS } });
  });

  // A pbs storage reads one namespace of its datastore: the server's own list.
  it("offers the picked datastore's namespaces", async () => {
    useAuthStore.setState({ permissions: ["manage:storage", "manage:pbs"] });
    await openAdd("Proxmox Backup Server", null);
    await pick("PBS server", "pbs01");
    await pick(/^Datastore/, "datastore01");
    await pick(/^Namespace/, "ns01");
    await user.click(screen.getByRole("button", { name: "Create storage" }));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toMatchObject({ params: { namespace: "ns01" } });
  });

  it("drops the datastore picked for one server when another is picked", async () => {
    useAuthStore.setState({ permissions: ["manage:storage", "manage:pbs"] });
    await openAdd("Proxmox Backup Server", null);
    await pick("PBS server", "pbs01");
    await pick(/^Datastore/, "datastore01");
    await pick("PBS server", "pbs02");

    expect(screen.getByLabelText("ID")).toHaveValue("");
    expect(
      screen.getByRole("button", { name: "Create storage" }),
    ).toBeDisabled();
  });
});

// "Default" in a select is the empty choice: the key is left out, not sent as the placeholder.
it("leaves out a select left on Default", async () => {
  await openAdd("Directory");
  fill(screen.getByLabelText(/^Directory path/), "/mnt/storage");
  await pick("Preallocation", "Off");
  await pick("Preallocation", "Default");
  expect(
    screen.getByRole("combobox", { name: "Preallocation" }),
  ).toHaveTextContent("Default");
  await user.click(screen.getByRole("button", { name: "Create storage" }));
  await waitFor(() => {
    expect(mockedPost).toHaveBeenCalled();
  });
  expect(sentBody()).toMatchObject({ params: { path: "/mnt/storage" } });
  expect(JSON.stringify(sentBody())).not.toMatch(/preallocation|_empty/);
});

// Proxmox's Directory editor preselects Disk image alone (DirEdit.js); the
// other types' defaults are in storage-edit.test.ts.
describe("AddStorageDialog — content", () => {
  it("preselects Disk images for a Directory store", async () => {
    await openAdd("Directory");
    fill(screen.getByLabelText(/^Directory path/), "/srv/store01");
    await user.click(screen.getByRole("button", { name: "Create storage" }));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toMatchObject({ params: { content: "images" } });
  });
});

// ContentTypeSelector.js: volume types on request, once every node accepts them.
describe("AddStorageDialog — volume types", () => {
  it("offers them when every node is at 9.2.29, and sends a volume type in place of its generic type", async () => {
    mockedList.mockResolvedValue([
      makeNode({ pve_version: "pve-manager/9.2.32/abcdef01" }),
    ]);
    await openAdd("Directory");
    fill(screen.getByLabelText(/^Directory path/), "/srv/store01");
    await user.click(
      await screen.findByRole("checkbox", { name: "Volume types" }),
    );
    await user.click(screen.getByText("Disk images (all VM)"));
    await user.click(screen.getByText("VM disk"));
    await user.click(screen.getByText("ISO images"));
    await user.click(screen.getByRole("button", { name: "Create storage" }));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toMatchObject({ params: { content: "vm-vol,iso" } });
  });

  it("does not offer them while a node is older", async () => {
    mockedList.mockResolvedValue([
      makeNode({ pve_version: "pve-manager/9.2.20/abcdef01" }),
    ]);
    await openAdd("Directory");
    await screen.findByText("Disk images");
    expect(screen.queryByRole("checkbox", { name: "Volume types" })).toBeNull();
  });
});

// ZFSEdit.js: the provider decides which fields apply, and Write cache is the
// inverse of nowritecache.
describe("AddStorageDialog — ZFS over iSCSI", () => {
  async function fillZFS() {
    await openAdd("ZFS over iSCSI");
    fill(screen.getByLabelText(/^Portal/), "192.0.2.10");
    fill(screen.getByLabelText(/^Pool/), "pool01");
    fill(screen.getByLabelText(/^Target\*?$/), "iqn.2024-01.com.example:t1");
  }

  it("sends Proxmox's defaults, and nowritecache when Write cache is unticked", async () => {
    await fillZFS();
    await user.click(screen.getByRole("checkbox", { name: /Write cache/ }));
    await user.click(screen.getByRole("button", { name: "Create storage" }));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toMatchObject({
      type: "zfs",
      params: {
        portal: "192.0.2.10",
        pool: "pool01",
        blocksize: "4k",
        iscsiprovider: "comstar",
        nowritecache: "1",
        content: "images",
      },
    });
  });

  it("asks LIO for a target portal group and sends no COMSTAR group", async () => {
    await fillZFS();
    fill(screen.getByLabelText(/^Target group/), "tg01");
    await pick(/iSCSI provider/, "LIO");
    expect(screen.queryByLabelText(/^Target group/)).toBeNull();
    expect(
      screen.getByRole("button", { name: "Create storage" }),
    ).toBeDisabled();
    fill(screen.getByLabelText(/^Target portal group/), "1");
    await user.click(screen.getByRole("button", { name: "Create storage" }));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    const body = sentBody() as { params: Record<string, string> };
    expect(body.params).toMatchObject({ iscsiprovider: "LIO", lio_tpg: "1" });
    expect(body.params).not.toHaveProperty("comstar_tg");
    expect(body.params).not.toHaveProperty("nowritecache");
  });
});

// libpve-storage-perl 9.1.23: Proxmox refuses nvmeof until every node runs 9.2.38.
describe("AddStorageDialog — NVMe over Fabrics", () => {
  it.each([
    [["pve-manager/9.2.38/abcdef01"], true],
    [["pve-manager/9.2.38/abcdef01", "pve-manager/9.2.37/abcdef01"], false],
  ])("with nodes %j, offers it: %s", async (versions, offered) => {
    mockedList.mockResolvedValue(
      versions.map((pve_version, i) =>
        makeNode({ id: `n${String(i)}`, pve_version }),
      ),
    );
    renderWithProviders(<AddStorageDialog clusterId="c1" />);
    await user.click(screen.getByRole("button", { name: "Add storage" }));
    await user.click(screen.getByRole("combobox", { name: "Type" }));
    await screen.findByRole("option", { name: "NFS" });
    await waitFor(() => {
      expect(
        !!screen.queryByRole("option", { name: "NVMe over Fabrics" }),
      ).toBe(offered);
    });
  });

  it.each([
    [false, "none"],
    [true, "images"],
  ])(
    "with Use namespaces directly ticked: %s, sends content %s",
    async (ticked, content) => {
      mockedList.mockResolvedValue([
        makeNode({ pve_version: "pve-manager/9.2.38/abcdef01" }),
      ]);
      renderWithProviders(<AddStorageDialog clusterId="c1" />);
      await user.click(screen.getByRole("button", { name: "Add storage" }));
      await waitFor(() => {
        expect(mockedList).toHaveBeenCalled();
      });
      await chooseType("NVMe over Fabrics");
      fill(screen.getByLabelText(/^Subsystem/), "nqn.2014-08.org.example:s1");
      fill(screen.getByLabelText(/^Portals/), "192.0.2.20");
      // Proxmox's NVMeOFEdit starts it unticked.
      const direct = screen.getByRole("checkbox", {
        name: "Use namespaces directly",
      });
      expect(direct).not.toBeChecked();
      if (ticked) await user.click(direct);
      await user.click(screen.getByRole("button", { name: "Create storage" }));
      await waitFor(() => {
        expect(mockedPost).toHaveBeenCalled();
      });
      expect(sentBody()).toMatchObject({
        type: "nvmeof",
        params: { subsysnqn: "nqn.2014-08.org.example:s1", content },
      });
    },
  );
});

// A plugin Proxmox lists as installed separately has no table here: its form is
// drawn from the schema, and its sensitive setting is a password sent once.
describe("AddStorageDialog — a third-party plugin", () => {
  const PLUGIN = {
    type: "custom01",
    origin: "custom",
    display_name: "Custom 01",
    content: { supported: ["images", "iso"], default: ["images"] },
    schema: {
      endpoint: {
        type: "string",
        optional: false,
        fixed: true,
        sensitive: false,
        advanced: false,
        hidden: false,
      },
      apisecret: {
        type: "string",
        optional: false,
        fixed: false,
        sensitive: true,
        advanced: false,
        hidden: false,
      },
    },
  };

  it("creates it with its own settings, and keeps the secret out of the mutation cache", async () => {
    mockedList.mockImplementation((url: string) =>
      Promise.resolve(url.includes("/plugins/storage") ? [PLUGIN] : []),
    );
    const queryClient = await openAdd("Custom 01 (plugin)");
    fill(screen.getByLabelText(/^Endpoint/), "192.0.2.9");
    const secret = screen.getByLabelText(/^Apisecret/);
    expect(secret).toHaveAttribute("type", "password");
    fill(secret, "CANARY-plugin-secret");
    await user.click(screen.getByRole("button", { name: "Create storage" }));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toMatchObject({
      type: "custom01",
      params: {
        endpoint: "192.0.2.9",
        apisecret: "CANARY-plugin-secret",
        content: "images",
      },
    });
    await waitFor(() => {
      expect(mutationCacheHolds(queryClient, "CANARY")).toBe(false);
    });
  });
});

describe("AddStorageDialog — Shared", () => {
  it("sends shared=1 for a Directory store when ticked, and no volume chain when not", async () => {
    await openAdd("Directory");
    fill(screen.getByLabelText(/^Directory path/), "/srv/store01");
    await user.click(screen.getByRole("checkbox", { name: /Shared/ }));
    await user.click(screen.getByRole("button", { name: "Create storage" }));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    const body = sentBody() as { params: Record<string, string> };
    expect(body.params["shared"]).toBe("1");
    expect(body.params).not.toHaveProperty("snapshot-as-volume-chain");
  });
});

describe("AddStorageDialog — Backup Retention", () => {
  it("starts on Keep all and sends keep-all=1, and masks the tab without backup content", async () => {
    await openAdd("Directory");
    fill(screen.getByLabelText(/^Directory path/), "/srv/store01");
    await user.click(screen.getByText("Backups"));
    await user.click(screen.getByRole("tab", { name: "Backup Retention" }));
    expect(
      screen.getByRole("checkbox", { name: "Keep all backups" }),
    ).toBeChecked();
    await user.click(screen.getByRole("tab", { name: "General" }));
    await user.click(screen.getByText("Backups"));
    expect(
      screen.getByRole("tab", { name: "Backup Retention" }),
    ).toBeDisabled();
    await user.click(screen.getByText("Backups"));
    await user.click(screen.getByRole("button", { name: "Create storage" }));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    const body = sentBody() as { params: Record<string, string> };
    expect(body.params["prune-backups"]).toBe("keep-all=1");
  });
});

describe("AddStorageDialog — this cluster's Ceph", () => {
  beforeEach(() => {
    useAuthStore.setState({ permissions: ["manage:storage", "view:ceph"] });
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === "/api/v1/clusters/c1/ceph/pools"
          ? [
              { pool_name: "store01", application_metadata: { rbd: {} } },
              {
                pool_name: "cephfs_data",
                application_metadata: { cephfs: {} },
              },
              { pool_name: ".mgr", application_metadata: { mgr: {} } },
              { pool_name: "store02" },
            ]
          : [],
      ),
    );
  });

  // Proxmox's RBD window picks the pool from its own Ceph's list, offering a
  // pool with the rbd application or none (pveCephPoolSelector), the first
  // chosen; with Monitor hosts typed it is another cluster's, and text.
  it("offers only the cluster's RBD pools, and sends the one chosen", async () => {
    await openAdd("RBD (Ceph)");

    const picker = await screen.findByRole("combobox", { name: "Ceph pool" });
    await waitFor(() => {
      expect(picker).toHaveTextContent("store01");
    });
    await user.click(picker);
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([
      "store01",
      "store02",
    ]);
    await user.click(screen.getByRole("option", { name: "store02" }));
    await user.click(screen.getByRole("button", { name: "Create storage" }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({
      storage: "store01",
      type: "rbd",
      params: { pool: "store02", content: "images" },
    });
  });

  // A pool destroyed since the list was cached must not be offered again.
  it("reads the pool list afresh, not from a cache that still holds a destroyed pool", async () => {
    const client = createAppQueryClient(); // the app's cache times: 5 minutes fresh
    client.setQueryData(
      ["clusters", "c1", "ceph", "pools"],
      [{ pool_name: "store03", application_metadata: { rbd: {} } }],
    );
    renderWithProviders(<AddStorageDialog clusterId="c1" />, { client });
    await user.click(screen.getByRole("button", { name: "Add storage" }));
    await chooseType("RBD (Ceph)");
    const picker = await screen.findByRole("combobox", { name: "Ceph pool" });
    await waitFor(() => {
      expect(picker).toHaveTextContent("store01");
    });
    await user.click(picker);
    expect(screen.queryByRole("option", { name: "store03" })).toBeNull();
  });

  // Proxmox keeps a text field of its own for another cluster's pool: the one
  // picked from this cluster's list must not go to the other cluster, while
  // one typed by hand (no view:ceph, so no list) is the operator's to keep.
  it.each([
    { name: "drops a pool picked from the list", typed: undefined },
    { name: "keeps a pool typed by hand", typed: "store03" },
  ])("$name once Monitor hosts names another cluster", async ({ typed }) => {
    if (typed !== undefined) {
      useAuthStore.setState({ permissions: ["manage:storage"] });
    }
    await openAdd("RBD (Ceph)");
    if (typed === undefined) {
      const picker = await screen.findByRole("combobox", { name: "Ceph pool" });
      await waitFor(() => {
        expect(picker).toHaveTextContent("store01");
      });
    } else {
      fill(screen.getByLabelText("Ceph pool"), typed);
    }

    fill(screen.getByLabelText("Monitor hosts"), "192.0.2.11");
    expect(screen.getByLabelText("Ceph pool")).toHaveValue(typed ?? "");
    fill(screen.getByLabelText(/^Keyring/), "[client.admin]\n\tkey = x\n");
    await user.click(screen.getByRole("button", { name: "Create storage" }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({
      storage: "store01",
      type: "rbd",
      params: {
        ...(typed === undefined ? {} : { pool: typed }),
        monhost: "192.0.2.11",
        keyring: "[client.admin]\n\tkey = x\n",
        content: "images",
      },
    });
  });
});

describe("AddStorageDialog — scan pickers", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  const SCAN_NODES = [
    {
      name: "pve-01",
      status: "online",
      pve_version: "pve-manager/9.3.1/abcdef",
    },
  ];

  beforeEach(() => {
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === "/api/v1/clusters/c1/nodes"
          ? SCAN_NODES
          : path.startsWith("/api/v1/clusters/c1/scan/nfs")
            ? [{ path: "/export/backups", options: "rw" }]
            : [],
      ),
    );
  });

  it("offers a typed NFS server's exports and fills the pick into the export", async () => {
    await openAdd("NFS");
    fill(screen.getByLabelText(/^Server/), "192.0.2.30");
    await user.click(
      await screen.findByRole(
        "combobox",
        { name: /Export path/ },
        { timeout: 3000 },
      ),
    );
    await user.click(await screen.findByText("/export/backups"));

    expect(mockedList).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/scan/nfs?node=pve-01&server=192.0.2.30",
    );
    expect(
      screen.getByRole("combobox", { name: /Export path/ }),
    ).toHaveTextContent("/export/backups");
  });

  it("scans CIFS only when asked, with the password in the body and in no cache key", async () => {
    const mockedPostList = vi.mocked(apiClient.postList);
    mockedPostList.mockResolvedValue([{ share: "backups", description: "" }]);
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const queryClient = await openAdd("CIFS/SMB");
    fill(screen.getByLabelText(/^Server/), "nas01");
    fill(screen.getByLabelText("Password"), "CANARY-share-password");
    const scanButton = screen.getByRole("button", { name: "Scan for shares" });
    await waitFor(() => {
      expect(scanButton).toBeEnabled();
    });
    // Past the debounce an NFS scan would have fired; a login must wait for the click.
    await act(() => vi.advanceTimersByTimeAsync(SCAN_DEBOUNCE_MS + 100));
    expect(mockedPostList).not.toHaveBeenCalled();

    await user.click(scanButton);

    await waitFor(() => {
      expect(mockedPostList).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/scan/cifs",
        {
          server: "nas01",
          node: "pve-01",
          password: "CANARY-share-password",
        },
      );
    });
    expect(JSON.stringify(mockedList.mock.calls)).not.toContain("CANARY");
    expect(
      JSON.stringify(
        queryClient
          .getQueryCache()
          .getAll()
          .map((q) => q.queryKey),
      ),
    ).not.toContain("CANARY");
  });
});

// libpve-storage-perl 9.0.1 dropped GlusterFS: offered while a node is older.
describe("AddStorageDialog — GlusterFS", () => {
  it.each([
    ["pve-manager/9.3.1/abcdef01", false],
    ["pve-manager/8.4.1/abcdef01", true],
    ["", true],
  ])("with a node at %s, offers it: %s", async (pve_version, offered) => {
    mockedList.mockResolvedValue([makeNode({ pve_version })]);
    renderWithProviders(<AddStorageDialog clusterId="c1" />);
    await user.click(screen.getByRole("button", { name: "Add storage" }));
    await waitFor(() => {
      expect(mockedList).toHaveBeenCalled();
    });
    await user.click(screen.getByRole("combobox", { name: "Type" }));
    await screen.findByRole("option", { name: "NFS" });
    await waitFor(() => {
      expect(!!screen.queryByRole("option", { name: "GlusterFS" })).toBe(
        offered,
      );
    });
  });
});
