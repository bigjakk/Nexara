import { beforeEach, describe, expect, it, onTestFinished, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { QueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { useAuthStore } from "@/stores/auth-store";
import { usePBSKeyStore } from "@/stores/pbs-key-store";
import { deferred } from "@/test/fake-server";
import { renderWithProviders } from "@/test/test-utils";
import type { User } from "@/types/api";
import { EditStorageDialog } from "./EditStorageDialog";
import { PendingPBSKeyDialog } from "./PendingPBSKey";
import type {
  StorageConfigResponse,
  StorageWriteResponse,
} from "../types/storage";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const mockedGet = vi.mocked(apiClient.get);
const mockedList = vi.mocked(apiClient.list);
const mockedPut = vi.mocked(apiClient.put);

// Synthetic fingerprint, and a synthetic key file whose data member is a marker.
const FINGERPRINT =
  "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99";
const GENERATED_KEY =
  '{"kdf":null,"data":"CANARY-generated-key-material","fingerprint":"aa:bb:cc:dd:ee:ff:00:11"}';
const PASTED_KEY =
  '{"kdf":null,"data":"CANARY-pasted-key-material","fingerprint":"11:22:33:44:55:66:77:88"}';

const UPDATE_URL = "/api/v1/clusters/c1/storage/s1";

const OPERATOR: User = {
  id: "user-operator",
  email: "operator@example.com",
  display_name: "Operator",
  role: "user",
};
const SOMEONE_ELSE: User = {
  id: "user-other",
  email: "other@example.com",
  display_name: "Other",
  role: "user",
};

function signIn(user: User | null) {
  act(() => {
    useAuthStore.setState({
      user,
      permissions: [],
      isAuthenticated: user !== null,
    });
  });
}

/** Holds the next PUT until the returned function answers it. */
function holdTheAnswer(): (response: StorageWriteResponse) => void {
  let answer: (response: StorageWriteResponse) => void = () => undefined;
  mockedPut.mockImplementation(
    () =>
      new Promise<StorageWriteResponse>((resolve) => {
        answer = resolve;
      }),
  );
  return (response) => {
    answer(response);
  };
}

const GENERATED_ANSWER: StorageWriteResponse = {
  status: "updated",
  storage: "store01",
  generated_encryption_key: GENERATED_KEY,
};

function pbsConfig(
  over: Partial<StorageConfigResponse> = {},
): StorageConfigResponse {
  return {
    storage: "store01",
    type: "pbs",
    content: "backup",
    server: "pbs.example.com",
    datastore: "datastore01",
    username: "backup@pbs",
    fingerprint: "AA:BB:CC:00:11:22",
    ...over,
  };
}

/**
 * Opens the editor beside the app-wide must-save dialog, as the app has them:
 * a generated key reaches that dialog through usePBSKeyStore, not through the
 * editor. The QueryClient is returned so a test can look inside its caches.
 * `readOnly` opens it as a role without manage:storage does, from Configuration.
 */
async function openEditor(
  config: StorageConfigResponse,
  storageType = "pbs",
  readOnly = false,
) {
  mockedGet.mockResolvedValue(config);
  const user = userEvent.setup();
  const { queryClient } = renderWithProviders(
    <>
      <EditStorageDialog
        clusterId="c1"
        storageId="s1"
        storageName="store01"
        storageType={storageType}
        readOnly={readOnly}
      />
      <PendingPBSKeyDialog />
    </>,
  );
  await user.click(
    screen.getByRole("button", { name: readOnly ? "Configuration" : "Edit" }),
  );
  // Read-only, the form is in once its Enable box is: there is no Save.
  await (readOnly
    ? screen.findByRole("checkbox", { name: "Enable" })
    : screen.findByRole("button", { name: "Save changes" }));
  return { user, queryClient };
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
 * Everything written to the console from here to the end of the test, as one
 * string to search. An object is searched as its JSON and an Error by its
 * message and stack, so a key inside either counts.
 */
function watchConsole(): () => string {
  const spies = [
    vi.spyOn(console, "log"),
    vi.spyOn(console, "info"),
    vi.spyOn(console, "warn"),
    vi.spyOn(console, "error"),
    vi.spyOn(console, "debug"),
  ];
  onTestFinished(() => {
    for (const spy of spies) spy.mockRestore();
  });
  const text = (value: unknown): string => {
    if (value instanceof Error) return `${value.message}\n${value.stack ?? ""}`;
    if (typeof value !== "object" || value === null) return String(value);
    try {
      return JSON.stringify(value);
    } catch {
      return ""; // a cycle, which JSON cannot write
    }
  };
  return () =>
    spies.flatMap((spy) => spy.mock.calls.flat().map(text)).join("\n");
}

/** The body of the one PUT the dialog sent. */
function sentBody(): unknown {
  expect(mockedPut).toHaveBeenCalledTimes(1);
  const call = mockedPut.mock.calls[0];
  if (!call) throw new Error("no PUT was sent");
  expect(call[0]).toBe(UPDATE_URL);
  return call[1];
}

describe("EditStorageDialog — PBS encryption", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    usePBSKeyStore.setState({ pending: [] });
    signIn(OPERATOR);
    mockedList.mockResolvedValue([]);
    mockedPut.mockResolvedValue({ status: "updated", storage: "store01" });
  });

  it("shows an existing key's fingerprint read-only, with no editable key field", async () => {
    await openEditor(pbsConfig({ "encryption-key": FINGERPRINT }));

    expect(
      screen.getByText(/Encryption enabled — fingerprint/),
    ).toBeInTheDocument();
    const shown = screen.getByText("AA:BB:CC:DD:EE:FF:00:11");
    expect(shown).toHaveAttribute("title", FINGERPRINT);
    // Nothing editable holds it, and no key field exists until one is asked for.
    expect(screen.queryByDisplayValue(FINGERPRINT)).toBeNull();
    expect(screen.queryByLabelText("Key")).toBeNull();
    expect(
      screen.getByRole("radio", { name: "Keep the current key" }),
    ).toBeChecked();
  });

  it("shows a key recorded without a fingerprint as enabled", async () => {
    await openEditor(pbsConfig({ "encryption-key": "1" }));

    expect(screen.getByText("Encryption enabled")).toBeInTheDocument();
    // The status line's, not the "TLS fingerprint" field's label.
    expect(screen.queryByText(/enabled — fingerprint/)).toBeNull();
  });

  it("Keep sends nothing about the key", async () => {
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );

    await user.click(screen.getByLabelText("Enable"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({ params: { disable: "1" } });
  });

  it("Remove sends the delete, after warning that old backups need the current key", async () => {
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );

    await user.click(screen.getByRole("radio", { name: "Remove the key" }));
    expect(
      screen.getByText(/can only be restored with\s+the current key/),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({ params: {}, delete: "encryption-key" });
    // Wait for onSuccess to have run — the form closes there — before
    // asserting it opened no save dialog.
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
    });
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("Cancel forgets an abandoned choice, so reopening starts from Keep", async () => {
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );

    await user.click(screen.getByRole("radio", { name: "Remove the key" }));
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("button", { name: "Edit" }));
    await screen.findByRole("button", { name: "Save changes" });

    expect(
      screen.getByRole("radio", { name: "Keep the current key" }),
    ).toBeChecked();
    expect(
      screen.queryByText(/can only be restored with\s+the current key/),
    ).toBeNull();
    expect(mockedPut).not.toHaveBeenCalled();
  });

  it("hands over the key even when the editor was closed before the answer came", async () => {
    let answer: (response: StorageWriteResponse) => void = () => undefined;
    mockedPut.mockImplementation(
      () =>
        new Promise<StorageWriteResponse>((resolve) => {
          answer = resolve;
        }),
    );
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );

    await user.click(screen.getByRole("radio", { name: "Replace the key" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });

    // Closing resets the mutation the editor observes, so a key delivered by
    // the mutate call's own callback would be lost here; the hook's callback
    // runs from the mutation itself.
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();

    answer({
      status: "updated",
      storage: "store01",
      generated_encryption_key: GENERATED_KEY,
    });

    await screen.findByRole("alertdialog");
    expect(screen.getByLabelText("Encryption key")).toHaveValue(GENERATED_KEY);
  });

  it("Cancel closes the editor while the save runs, and the key still arrives", async () => {
    const answer = holdTheAnswer();
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );
    await user.click(screen.getByRole("radio", { name: "Replace the key" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });

    // As Escape and the close button do.
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).toBeNull();

    answer(GENERATED_ANSWER);
    await screen.findByRole("alertdialog");
    expect(screen.getByLabelText("Encryption key")).toHaveValue(GENERATED_KEY);
  });

  it("keeps a key answered after the session ended for the user who saved, and shows it when they sign back in", async () => {
    const answer = holdTheAnswer();
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );
    await user.click(screen.getByRole("radio", { name: "Replace the key" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });

    signIn(null);
    answer(GENERATED_ANSWER);
    await waitFor(() => {
      expect(usePBSKeyStore.getState().pending).toHaveLength(1);
    });
    expect(screen.queryByRole("alertdialog")).toBeNull();

    signIn(OPERATOR);
    expect(await screen.findByLabelText("Encryption key")).toHaveValue(
      GENERATED_KEY,
    );
  });

  it("shows no one a key answered after someone else signed in", async () => {
    const answer = holdTheAnswer();
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );
    await user.click(screen.getByRole("radio", { name: "Replace the key" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });

    signIn(SOMEONE_ELSE);
    answer(GENERATED_ANSWER);
    // The editor closes once the answer has been handled, key and all.
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
    });

    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(usePBSKeyStore.getState().pending).toEqual([]);
  });

  it("shows no one a key from a save sent with no one signed in", async () => {
    signIn(null);
    mockedPut.mockResolvedValue(GENERATED_ANSWER);
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );
    await user.click(screen.getByRole("radio", { name: "Replace the key" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
    });
    expect(usePBSKeyStore.getState().pending).toEqual([]);

    signIn(OPERATOR);
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("leaves no key in the mutation cache once the save is done", async () => {
    mockedPut.mockResolvedValue({
      status: "updated",
      storage: "store01",
      generated_encryption_key: GENERATED_KEY,
    });
    const { user, queryClient } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );
    // The positive control: the key really did pass through the cache, so
    // its absence afterwards is not merely a cache that never saw it.
    let cacheSawKey = false;
    const unsubscribe = queryClient.getMutationCache().subscribe(() => {
      if (mutationCacheHolds(queryClient, "CANARY-generated-key-material")) {
        cacheSawKey = true;
      }
    });

    await user.click(screen.getByRole("radio", { name: "Replace the key" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByRole("alertdialog");

    await waitFor(() => {
      expect(
        mutationCacheHolds(queryClient, "CANARY-generated-key-material"),
      ).toBe(false);
    });
    unsubscribe();
    expect(cacheSawKey).toBe(true);
    // The must-save dialog still holds it, from usePBSKeyStore.
    expect(screen.getByLabelText("Encryption key")).toHaveValue(GENERATED_KEY);
  });

  it("never writes a generated key to the console, from the answer to Done", async () => {
    const consoleText = watchConsole();
    mockedPut.mockResolvedValue({
      status: "updated",
      storage: "store01",
      generated_encryption_key: GENERATED_KEY,
    });
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );

    await user.click(screen.getByRole("radio", { name: "Replace the key" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByRole("alertdialog");
    await user.click(screen.getByLabelText("I have saved this key"));
    await user.click(screen.getByRole("button", { name: "Done" }));

    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(consoleText()).not.toContain("CANARY-generated-key-material");
  });

  it("Replace with an auto-generated key sends autogen and shows the key the response carried", async () => {
    mockedPut.mockResolvedValue({
      status: "updated",
      storage: "store01",
      generated_encryption_key: GENERATED_KEY,
    });
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );

    await user.click(screen.getByRole("radio", { name: "Replace the key" }));
    expect(
      screen.getByRole("radio", { name: "Auto-generate a new key" }),
    ).toBeChecked();
    expect(
      screen.getByText(/can only be restored with\s+the current key/),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    const dialog = await screen.findByRole("alertdialog");
    expect(sentBody()).toEqual({ params: { "encryption-key": "autogen" } });
    // No cluster list loaded here, so the cluster is named by its ID.
    expect(dialog).toHaveTextContent("for store01 on the cluster with ID c1.");
    expect(screen.getByLabelText("Encryption key")).toHaveValue(GENERATED_KEY);
  });

  it("files the key under the storage's cluster, named from the cluster list", async () => {
    mockedPut.mockResolvedValue(GENERATED_ANSWER);
    const { user, queryClient } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );
    // As AppShell keeps it loaded — its useClusters() holds the query, which
    // gcTime 0 would otherwise drop at once: another cluster first, then this
    // one.
    queryClient.setQueryDefaults(["clusters"], { gcTime: Infinity });
    queryClient.setQueryData(
      ["clusters"],
      [
        { id: "c2", name: "cluster02" },
        { id: "c1", name: "cluster01" },
      ],
    );

    await user.click(screen.getByRole("radio", { name: "Replace the key" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    expect(await screen.findByRole("alertdialog")).toHaveTextContent(
      "for store01 on cluster cluster01.",
    );
    expect(usePBSKeyStore.getState().pending).toEqual([
      expect.objectContaining({
        cluster: "c1",
        clusterName: "cluster01",
        storage: "store01",
      }),
    ]);
  });

  it("says where the key is when an auto-generate response carries none", async () => {
    const { user } = await openEditor(pbsConfig());

    await user.click(
      screen.getByRole("radio", { name: "Auto-generate a key" }),
    );
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    await screen.findByRole("alertdialog");
    expect(
      screen.getByText("/etc/pve/priv/storage/store01.enc"),
    ).toBeInTheDocument();
  });

  it("Replace with a pasted key sends that JSON and shows no save dialog", async () => {
    // Proxmox echoes a supplied key back; the dialog must not mistake the
    // echo for a generated key.
    mockedPut.mockResolvedValue({
      status: "updated",
      storage: "store01",
      generated_encryption_key: PASTED_KEY,
    });
    const { user } = await openEditor(
      pbsConfig({ "encryption-key": FINGERPRINT }),
    );

    await user.click(screen.getByRole("radio", { name: "Replace the key" }));
    await user.click(
      screen.getByRole("radio", { name: "Use an existing key" }),
    );
    await user.click(screen.getByLabelText("Key"));
    await user.paste(PASTED_KEY);
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({ params: { "encryption-key": PASTED_KEY } });
    // Give a save dialog every chance to appear before asserting it did not.
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
    });
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(usePBSKeyStore.getState().pending).toEqual([]);
  });

  it("offers no saved login for the storage's password", async () => {
    await openEditor(pbsConfig());

    expect(screen.getByLabelText(/^Password/)).toHaveAttribute(
      "autocomplete",
      "new-password",
    );
    // Only the credential: the username is an ordinary field.
    expect(screen.getByLabelText(/^Username/)).not.toHaveAttribute(
      "autocomplete",
    );
  });

  it("loads a key from a file", async () => {
    const { user } = await openEditor(pbsConfig());

    await user.click(
      screen.getByRole("radio", { name: "Use an existing key" }),
    );
    await user.upload(
      screen.getByLabelText("Key file"),
      new File([PASTED_KEY], "store01.enc", { type: "application/json" }),
    );

    await waitFor(() => {
      expect(screen.getByLabelText("Key")).toHaveValue(PASTED_KEY);
    });
  });

  it("refuses a pasted text that is not a key", async () => {
    const { user } = await openEditor(pbsConfig());

    await user.click(
      screen.getByRole("radio", { name: "Use an existing key" }),
    );
    await user.click(screen.getByLabelText("Key"));
    await user.paste("autogen");

    expect(screen.getByText(/This is not JSON/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  });
});

describe("EditStorageDialog — Ceph keyring", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    usePBSKeyStore.setState({ pending: [] });
    signIn(OPERATOR);
    mockedList.mockResolvedValue([]);
    mockedPut.mockResolvedValue({ status: "updated", storage: "store01" });
  });

  const rbdConfig: StorageConfigResponse = {
    storage: "store01",
    type: "rbd",
    content: "images",
    monhost: "192.0.2.11,192.0.2.12",
    pool: "rbd",
    username: "admin",
    // The read never carries it; if it ever did, the dialog must not show it.
    keyring: "STORED-KEYRING-MUST-NOT-BE-SHOWN",
  };

  it("sends the keyring's contents, and starts empty", async () => {
    const { user } = await openEditor(rbdConfig, "rbd");

    const keyring = screen.getByLabelText(/^Keyring/);
    expect(keyring).toHaveValue("");
    // Proxmox already holds this external cluster's keyring, so leaving the
    // field empty is a valid edit.
    expect(screen.getByRole("button", { name: "Save changes" })).toBeEnabled();
    await user.click(keyring);
    await user.paste("[client.admin]\n\tkey = CANARY-keyring-contents\n");
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({
      params: { keyring: "[client.admin]\n\tkey = CANARY-keyring-contents\n" },
    });
  });

  it("needs a keyring to point the cluster's own Ceph at another cluster", async () => {
    const ownCeph: StorageConfigResponse = { ...rbdConfig };
    delete ownCeph.monhost;
    const { user } = await openEditor(ownCeph, "rbd");

    await user.type(screen.getByLabelText("Monitor hosts"), "192.0.2.11");
    // The keyring Proxmox has is this cluster's own admin keyring, which is no
    // credential for another cluster.
    const keyring = screen.getByLabelText(/^Keyring/);
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
    await user.click(keyring);
    await user.paste("[client.admin]\n\tkey = CANARY-keyring-contents\n");
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({
      params: {
        monhost: "192.0.2.11",
        keyring: "[client.admin]\n\tkey = CANARY-keyring-contents\n",
      },
    });
  });

  it("offers no keyring for the cluster's own Ceph", async () => {
    const ownCeph: StorageConfigResponse = { ...rbdConfig };
    delete ownCeph.monhost;
    await openEditor(ownCeph, "rbd");

    expect(screen.queryByLabelText(/^Keyring/)).toBeNull();
  });
});

// GET .../config takes only view:storage, so a role without manage:storage
// reads the configuration from Configuration: every field disabled, no Save,
// and a secret field as blank as it is to an editor.
describe("EditStorageDialog — read-only", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    signIn(OPERATOR);
    mockedList.mockResolvedValue([]);
  });

  it("shows a PBS store's settings, and offers no change", async () => {
    await openEditor(pbsConfig({ "encryption-key": FINGERPRINT }), "pbs", true);

    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
    const server = screen.getByLabelText(/^Server/);
    expect(server).toHaveValue("pbs.example.com");
    expect(server).toBeDisabled();
    const password = screen.getByLabelText(/^Password or API token/);
    expect(password).toHaveValue("");
    expect(password).toBeDisabled();
    expect(screen.getByText("AA:BB:CC:DD:EE:FF:00:11")).toBeInTheDocument();
    expect(
      screen.getByRole("radio", { name: "Keep the current key" }),
    ).toBeDisabled();
    expect(screen.getByRole("checkbox", { name: "Enable" })).toBeDisabled();
    expect(screen.getByText("Backups")).toBeInTheDocument();
  });

  // Radix opens a Select on pointerdown, which a disabled fieldset does not
  // stop, so the Select is disabled in its own right.
  it("opens no Select", async () => {
    const { user } = await openEditor(
      { storage: "store01", type: "dir", content: "images" },
      "dir",
      true,
    );

    const preallocation = screen.getByRole("combobox", {
      name: /^Preallocation/,
    });
    await user.click(preallocation);
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  // Every key Proxmox returned that the form has no field for (Config.pm read).
  it("lists what the form has no field for, under Set outside Nexara", async () => {
    await openEditor(
      {
        storage: "store01",
        type: "dir",
        content: "images",
        path: "/srv/store01",
        other: { "create-subdirs": "0" },
      },
      "dir",
      true,
    );

    expect(screen.getByText("Set outside Nexara")).toBeInTheDocument();
    expect(screen.getByText("create-subdirs")).toBeInTheDocument();
  });

  // ZFS over iSCSI's own keys arrive under `other`: the form reads them from there.
  it("fills a plugin's own keys from what the read held under other, and does not list them twice", async () => {
    await openEditor(
      {
        storage: "store01",
        type: "zfs",
        content: "images",
        other: {
          portal: "192.0.2.10",
          iscsiprovider: "LIO",
          lio_tpg: "tpg1",
          "create-subdirs": "0",
        },
      },
      "zfs",
      true,
    );

    expect(screen.getByLabelText(/^Target portal group/)).toHaveValue("tpg1");
    expect(screen.queryByLabelText(/^Target group/)).toBeNull();
    expect(screen.getByText("create-subdirs")).toBeInTheDocument();
    expect(screen.queryByText("lio_tpg")).toBeNull();
  });

  it("shows no keyring field for an external Ceph store", async () => {
    await openEditor(
      {
        storage: "store01",
        type: "rbd",
        content: "images",
        monhost: "192.0.2.11,192.0.2.12",
      },
      "rbd",
      true,
    );

    const monitors = screen.getByLabelText("Monitor hosts");
    expect(monitors).toHaveValue("192.0.2.11,192.0.2.12");
    expect(monitors).toBeDisabled();
    expect(screen.queryByLabelText(/^Keyring/)).toBeNull();
  });
});

describe("EditStorageDialog — iSCSI content", () => {
  it("leaves content alone when the store's vm-vol content was not touched", async () => {
    const { user } = await openEditor(
      {
        storage: "store01",
        type: "iscsi",
        content: "vm-vol",
        portal: "192.0.2.10",
        target: "iqn.2026-01.com.example:target01",
      },
      "iscsi",
    );

    await user.click(screen.getByLabelText("Enable"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({ params: { disable: "1" } });
  });
});

describe("EditStorageDialog — digest", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockedList.mockResolvedValue([]);
    mockedPut.mockResolvedValue({ status: "updated", storage: "store01" });
  });

  // A failed refresh stands until the next read ends: reopened, the dialog
  // reads again and shows the form loading, not the failure before.
  it("shows no earlier failure while a reopen reads the storage again", async () => {
    const dir = { storage: "store01", type: "dir", path: "/srv/store01" };
    const { user, queryClient } = await openEditor(dir, "dir");
    const read = queryClient
      .getQueryCache()
      .find({ queryKey: ["clusters", "c1", "storage", "s1", "config"] });
    read?.setOptions({ ...read.options, gcTime: 60_000 });
    mockedGet.mockRejectedValue(new Error("unreachable"));
    await act(async () => {
      await queryClient.refetchQueries();
    });
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    mockedGet.mockReturnValue(deferred<typeof dir>().promise);
    await user.click(screen.getByRole("button", { name: "Edit" }));
    await waitFor(() => {
      expect(mockedGet).toHaveBeenCalledTimes(3);
    });
    expect(
      screen.queryByText("Failed to load storage configuration."),
    ).not.toBeInTheDocument();
  });

  // The digest belongs to the read the form came from: a refetch while the
  // dialog is open must not swap it for a newer one.
  it("sends the digest it opened with, even after a refetch", async () => {
    const { user, queryClient } = await openEditor(
      { storage: "store01", type: "dir", path: "/srv/store01", digest: "d1" },
      "dir",
    );
    mockedGet.mockResolvedValue({
      storage: "store01",
      type: "dir",
      path: "/srv/store01",
      digest: "d2",
    });
    await act(() => queryClient.refetchQueries());
    await user.click(screen.getByRole("checkbox", { name: "Enable" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(sentBody()).toEqual({ params: { disable: "1" }, digest: "d1" });
    });
  });
  it("sends the digest of a fresh read, not the previous open's cached one", async () => {
    const dir = { storage: "store01", type: "dir", path: "/srv/store01" };
    const { user, queryClient } = await openEditor(
      { ...dir, digest: "d1" },
      "dir",
    );
    // Keep the closed dialog's read, as the app's default cache time does.
    const read = queryClient
      .getQueryCache()
      .find({ queryKey: ["clusters", "c1", "storage", "s1", "config"] });
    read?.setOptions({ ...read.options, gcTime: 60_000 });
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    mockedGet.mockResolvedValue({ ...dir, digest: "d2" });
    await user.click(screen.getByRole("button", { name: "Edit" }));
    await screen.findByRole("button", { name: "Save changes" });
    await user.click(screen.getByRole("checkbox", { name: "Enable" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(sentBody()).toMatchObject({ digest: "d2" });
    });
  });

  it.each([
    ["lands", true],
    ["fails", false],
  ])(
    "offers no form on a reopen until the fresh read %s",
    async (_name, lands) => {
      const dir = { storage: "store01", type: "dir", path: "/srv/store01" };
      const { user, queryClient } = await openEditor(dir, "dir");
      const read = queryClient
        .getQueryCache()
        .find({ queryKey: ["clusters", "c1", "storage", "s1", "config"] });
      read?.setOptions({ ...read.options, gcTime: 60_000 });
      await user.click(screen.getByRole("button", { name: "Cancel" }));
      let settle: (c: typeof dir) => void = () => undefined;
      let fail: (e: Error) => void = () => undefined;
      mockedGet.mockReturnValue(
        new Promise((resolve, reject) => {
          settle = resolve;
          fail = reject;
        }),
      );
      await user.click(screen.getByRole("button", { name: "Edit" }));
      // The cached copy is there, but a form filled from it would drop the Save.
      expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
      if (lands) {
        settle({ ...dir, path: "/srv/store02" });
        await screen.findByRole("button", { name: "Save changes" });
      } else {
        fail(new Error("refresh failed"));
        await screen.findByText("Failed to load storage configuration.");
        expect(
          screen.queryByRole("button", { name: "Save changes" }),
        ).toBeNull();
      }
    },
  );

  it("sends delete=options when an NFS store's options are blanked", async () => {
    const { user } = await openEditor(
      {
        storage: "store01",
        type: "nfs",
        server: "192.0.2.10",
        export: "/export/backups",
        options: "vers=4",
      },
      "nfs",
    );
    await user.clear(screen.getByLabelText("NFS options"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    expect(sentBody()).toMatchObject({ delete: "options" });
  });
});

describe("EditStorageDialog — a type without a form", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockedList.mockResolvedValue([]);
  });

  it("lists an esxi store's own settings too, but no credential", async () => {
    await openEditor(
      {
        storage: "store01",
        type: "esxi",
        server: "192.0.2.20",
        username: "alice@pve",
        other: { "skip-cert-verification": "1" },
      },
      "esxi",
    );
    expect(screen.getByText("server")).toBeInTheDocument();
    expect(screen.getByText("192.0.2.20")).toBeInTheDocument();
    expect(screen.getByText("username")).toBeInTheDocument();
    expect(screen.getByText("skip-cert-verification")).toBeInTheDocument();
    expect(screen.queryByText("password")).toBeNull();
  });

  // A third-party plugin has no field map; the dialog used to throw.
  it.each([["acme-plugin", "acme-plugin"]])(
    "%s opens, lists its config read-only and edits nodes",
    async (type, label) => {
      const { user } = await openEditor(
        {
          storage: "store01",
          type,
          content: "images",
          other: {
            subsysnqn: "nqn.2026-01.com.example:store01",
            "fast-io-fail-tmo": "5",
          },
        },
        type,
      );
      expect(screen.getByText(label)).toBeInTheDocument();
      expect(screen.getByText("subsysnqn")).toBeInTheDocument();
      expect(
        screen.getByText("nqn.2026-01.com.example:store01"),
      ).toBeInTheDocument();
      mockedPut.mockResolvedValue({ status: "updated", storage: "store01" });
      await user.click(screen.getByRole("checkbox", { name: "Enable" }));
      await user.click(screen.getByRole("button", { name: "Save changes" }));
      await waitFor(() => {
        expect(sentBody()).toEqual({ params: { disable: "1" } });
      });
    },
  );
});

describe("EditStorageDialog — Backup Retention", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockedList.mockResolvedValue([]);
    mockedPut.mockResolvedValue({ status: "updated", storage: "store01" });
  });

  const dir = {
    storage: "store01",
    type: "dir",
    path: "/srv/store01",
    content: "backup,iso",
    "prune-backups": "keep-last=3",
    "max-protected-backups": 5,
  };

  it("sends only the changed prune-backups string and max-protected-backups (-1 unlimited)", async () => {
    const { user } = await openEditor(dir, "dir");
    await user.click(screen.getByRole("tab", { name: "Backup Retention" }));
    await user.type(screen.getByLabelText("Keep weekly"), "2");
    await user.clear(screen.getByLabelText("Maximum protected backups"));
    await user.type(screen.getByLabelText("Maximum protected backups"), "-1");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({
      params: {
        "prune-backups": "keep-last=3,keep-weekly=2",
        "max-protected-backups": "-1",
      },
    });
  });

  it("sends delete when every keep count is emptied", async () => {
    const { user } = await openEditor(dir, "dir");
    await user.click(screen.getByRole("tab", { name: "Backup Retention" }));
    await user.clear(screen.getByLabelText("Keep last"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalled();
    });
    expect(sentBody()).toEqual({
      params: {},
      delete: "prune-backups",
    });
  });

  it("hides the General panel while Backup Retention shows", async () => {
    const { user } = await openEditor(
      {
        storage: "store01",
        type: "dir",
        path: "/srv/store01",
        content: "backup",
      },
      "dir",
    );
    await user.click(screen.getByRole("tab", { name: "Backup Retention" }));
    // jsdom has no stylesheet, so the panel's hiding class is what is checked.
    const panel = screen
      .getByLabelText(/^Directory path/)
      .closest("[role=tabpanel]");
    expect(panel).toHaveAttribute("data-state", "inactive");
    expect(panel).toHaveClass("data-[state=inactive]:hidden");
  });
});
