import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { SnapshotTable } from "./SnapshotTable";
import type { PBSSnapshot } from "../types/backup";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

function snapshot(backupTime: number): PBSSnapshot {
  return {
    id: `snap-${String(backupTime)}`,
    pbs_server_id: "pbs-1",
    datastore: "datastore01",
    backup_type: "vm",
    backup_id: "121",
    backup_time: backupTime,
    size: 1024,
    verified: false,
    protected: false,
    comment: "",
    owner: "root@pam",
    last_seen_at: "",
    created_at: "",
    updated_at: "",
    ns: "",
    verify_state: "",
    crypt_mode: "",
  };
}

/** What the page grants, by the server's scope (BackupDashboardPage). */
interface Grants {
  canManage: boolean;
  canDelete: boolean;
  canRestore: boolean;
}

const NONE: Grants = { canManage: false, canDelete: false, canRestore: false };

function renderTable(snapshots: PBSSnapshot[], grants: Partial<Grants>) {
  return renderWithProviders(
    <SnapshotTable snapshots={snapshots} pbsId="pbs-1" {...NONE} {...grants} />,
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(
      String(path) === "/api/v1/pbs-servers"
        ? [{ id: "pbs-1", name: "pbs01", token_id: "backup@pbs!test" }]
        : [],
    ),
  );
  vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
});

// A group's owner is changed from any of its snapshots, offering the server's
// own token, which is what a storage made with that token signs in as.
describe("SnapshotTable — change owner", () => {
  it("gives the group to the server's token", async () => {
    const user = setupUser();
    renderTable([snapshot(1700000000), snapshot(1700086400)], {
      canManage: true,
    });

    await user.click(screen.getAllByText("121")[0] as HTMLElement);
    await user.click(
      screen.getByRole("button", { name: "Change owner of vm/121" }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent(
      "All 2 snapshots of vm/121 in the root namespace of datastore01",
    );
    await waitFor(() => {
      expect(screen.getByLabelText("New owner")).toHaveValue("backup@pbs!test");
    });

    await user.click(screen.getByRole("button", { name: "Change owner" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/pbs-1/datastores/datastore01/groups/owner",
        { backup_type: "vm", backup_id: "121", owner: "backup@pbs!test" },
      );
    });
  });

  // Filling in any other owner would make one unread click move the group off
  // the token a storage signs in as.
  it("fills in nothing when the server's token already owns the group", async () => {
    const user = setupUser();
    const owned = { ...snapshot(1700000000), owner: "backup@pbs!test" };
    renderTable([owned, snapshot(1700086400)], { canManage: true });

    await user.click(screen.getAllByText("121")[0] as HTMLElement);
    await user.click(
      screen.getByRole("button", { name: "Change owner of vm/121" }),
    );
    await screen.findByRole("dialog");
    expect(screen.getByLabelText("New owner")).toHaveValue("");
    expect(screen.getByRole("button", { name: "Change owner" })).toBeDisabled();
  });

  it("offers no change to a caller without manage:backup", async () => {
    const user = setupUser();
    renderTable([snapshot(1700000000)], {
      canDelete: true,
      canRestore: true,
    });

    await user.click(screen.getByText("121"));
    // The details are open: the change would sit beside their Owner.
    expect(screen.getByText("Last seen")).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Change owner of vm/121" }),
    ).not.toBeInTheDocument();
  });
});

// The list's comment is only a note's first line; saving it back would erase
// the rest, so the editor loads the whole note and saves all of it.
describe("SnapshotTable — notes", () => {
  const NOTE = "line 1\nline 2\nline 3";

  async function openEditor() {
    const user = setupUser();
    renderTable([{ ...snapshot(1700000000), comment: "line 1" }], {
      canManage: true,
    });
    await user.click(screen.getByText("121"));
    await user.click(
      screen.getByRole("button", {
        name: "Edit comment for vm-121-1700000000",
      }),
    );
    return user;
  }

  it("saves every line of a note saved without changes", async () => {
    vi.mocked(apiClient.get).mockResolvedValue({ comment: NOTE });
    const user = await openEditor();
    const field = await screen.findByLabelText("Note");
    await waitFor(() => {
      expect(field).toHaveValue(NOTE);
    });
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/pbs-1/datastores/datastore01/snapshots/notes",
        expect.objectContaining({ comment: NOTE }),
      );
    });
  });

  it("offers no field when the note cannot be read", async () => {
    vi.mocked(apiClient.get).mockRejectedValue(new Error("no answer"));
    await openEditor();
    expect(await screen.findByRole("alert")).toHaveTextContent("no answer");
    expect(screen.queryByLabelText("Note")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });
});

// Each action is offered only with its route's grant: protect, the comment and
// the owner take manage:backup on the server's scope, a delete delete:backup,
// and a restore manage:backup on a cluster.
describe("SnapshotTable — actions", () => {
  const ACTIONS: [string, keyof Grants][] = [
    ["Protect", "canManage"],
    ["Edit comment for vm-121-1700000000", "canManage"],
    ["Change owner of vm/121", "canManage"],
    ["Delete", "canDelete"],
    ["Restore", "canRestore"],
  ];

  it.each<[string, Partial<Grants>]>([
    ["no grant", {}],
    ["manage:backup", { canManage: true }],
    ["delete:backup", { canDelete: true }],
    ["a restore's manage:backup", { canRestore: true }],
  ])("with %s", async (_, grants) => {
    const user = setupUser();
    renderTable([snapshot(1700000000)], grants);
    await user.click(screen.getByText("121"));
    // With none of them there is no Actions column, and every row, the group's
    // and the opened snapshot's details too, spans exactly the columns there are.
    const [head, ...rows] = screen.getAllByRole<HTMLTableRowElement>("row");
    const width = (row: HTMLTableRowElement | undefined) =>
      [...(row?.cells ?? [])].reduce((n, cell) => n + cell.colSpan, 0);
    expect(
      screen.queryByRole("columnheader", { name: "Actions" }) !== null,
    ).toBe(Object.values(grants).some(Boolean));
    expect(rows.map(width)).toEqual(rows.map(() => width(head)));

    for (const [name, grant] of ACTIONS) {
      expect(screen.queryByRole("button", { name }) !== null, name).toBe(
        grants[grant] === true,
      );
    }
  });
});

// An opened snapshot lists its files and their sizes, read live from PBS (the
// collected list keeps neither), and its key by the fingerprint's first 23
// characters, as PBS's Content view names it.
describe("SnapshotTable — files", () => {
  it("lists an encrypted snapshot's files, their sizes and its key", async () => {
    const user = setupUser();
    const groupSnapshots =
      "/api/v1/pbs-servers/pbs-1/datastores/datastore01/groups/snapshots?backup_type=vm&backup_id=121";
    vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
      Promise.resolve(
        String(path) === groupSnapshots
          ? [
              {
                "backup-type": "vm",
                "backup-id": "121",
                "backup-time": 1700000000,
                fingerprint:
                  "aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99",
                files: [
                  {
                    filename: "drive-scsi0.img.fidx",
                    "crypt-mode": "encrypt",
                    size: 34359738368,
                  },
                  {
                    filename: "index.json.blob",
                    "crypt-mode": "sign-only",
                    size: 512,
                  },
                ],
              },
            ]
          : [],
      ),
    );
    renderTable([{ ...snapshot(1700000000), crypt_mode: "encrypt" }], {});
    await user.click(screen.getByText("121"));

    const files = await screen.findByRole("table", { name: "Files" });
    expect(
      within(files)
        .getAllByRole("row")
        .slice(1)
        .map((row) => row.textContent),
    ).toEqual([
      "drive-scsi0.img.fidx32.0 GiBEncrypted",
      "index.json.blob512 BSigned",
    ]);
    expect(
      screen.getByText("Encryption key: aa:bb:cc:dd:ee:ff:00:11"),
    ).toBeInTheDocument();
  });
});

// PBS's Content columns: a namespace picked narrows the table to it, a failed
// verification is not "Not verified", and the crypt mode is shown as PBS words it.
describe("SnapshotTable — namespaces, verification and encryption", () => {
  it.each<[string, Partial<PBSSnapshot>[], string | null, string[], string[]]>([
    [
      "the namespace filter narrows",
      [{ backup_id: "121" }, { backup_id: "122", ns: "ns01" }],
      "ns01",
      ["VM 122"],
      ["VM 121"],
    ],
    [
      "a failed verification reads Failed",
      [{ verify_state: "failed" }],
      null,
      ["Failed"],
      ["Not verified"],
    ],
    [
      "crypt mode encrypt reads Encrypted",
      [{ crypt_mode: "encrypt" }],
      null,
      ["Encrypted"],
      [],
    ],
  ])("%s", async (_, rows, ns, present, absent) => {
    const user = setupUser();
    renderTable(
      rows.map((row) => ({ ...snapshot(1700000000), ...row })),
      {},
    );
    if (ns !== null) {
      await user.selectOptions(
        screen.getByRole("combobox", { name: "Namespace" }),
        ns,
      );
    }
    for (const name of present) {
      expect(screen.getByRole("cell", { name })).toBeInTheDocument();
    }
    for (const name of absent) {
      expect(screen.queryByRole("cell", { name })).not.toBeInTheDocument();
    }
  });
});

// A namespace removed elsewhere must not stay picked: its groups would read 502s.
describe("SnapshotTable — a removed namespace", () => {
  it("returns the filter to all namespaces", async () => {
    const user = setupUser();
    const inNs = { ...snapshot(1700000000), ns: "ns01" };
    const view = renderTable([inNs], {});
    const namespace = () => screen.getByRole("combobox", { name: "Namespace" });
    await user.selectOptions(namespace(), "ns01");
    expect(namespace()).toHaveValue("ns01");

    view.rerender(
      <SnapshotTable
        snapshots={[snapshot(1700000000)]}
        pbsId="pbs-1"
        {...NONE}
      />,
    );
    await waitFor(() => {
      expect(namespace()).toHaveValue("*");
    });
  });
});

// The PBS is shared and one group can be in several namespaces of a datastore,
// so a confirmation says which namespace it acts in.
describe("SnapshotTable — the dialogs name the namespace", () => {
  it.each<[string, (user: ReturnType<typeof setupUser>) => Promise<void>]>([
    [
      "delete",
      async (user) => {
        await user.click(screen.getByRole("button", { name: "Delete" }));
      },
    ],
    [
      "change owner",
      async (user) => {
        await user.click(screen.getByText("121"));
        await user.click(
          screen.getByRole("button", { name: "Change owner of vm/121" }),
        );
      },
    ],
  ])("%s", async (_, open) => {
    const user = setupUser();
    renderTable([{ ...snapshot(1700000000), ns: "ns01" }], {
      canManage: true,
      canDelete: true,
    });
    await open(user);
    expect(await screen.findByRole("dialog")).toHaveTextContent(
      "namespace ns01 of datastore01",
    );
  });
});

// Removing a namespace is held behind its name and keeps the backup groups
// unless asked to remove them: PBS then removes only namespaces that hold none.
describe("SnapshotTable — remove a namespace", () => {
  it("asks for the name and sends delete_groups false", async () => {
    vi.mocked(apiClient.delete).mockResolvedValue({ status: "deleted" });
    const user = setupUser();
    renderTable([{ ...snapshot(1700000000), ns: "ns01" }], { canDelete: true });
    await user.selectOptions(
      screen.getByRole("combobox", { name: "Datastore" }),
      "datastore01",
    );
    await user.selectOptions(
      screen.getByRole("combobox", { name: "Namespace" }),
      "ns01",
    );
    await user.click(screen.getByRole("button", { name: "Remove namespace" }));

    const dialog = within(await screen.findByRole("alertdialog"));
    const confirm = dialog.getByRole("button", { name: "Remove namespace" });
    expect(confirm).toBeDisabled();
    await user.type(dialog.getByLabelText("Type ns01 to confirm"), "ns01");
    await user.click(confirm);
    await waitFor(() => {
      expect(apiClient.delete).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/pbs-1/datastores/datastore01/namespaces",
        { ns: "ns01", delete_groups: false },
      );
    });
  });
});

// A group's Remove is held behind the group's name, and removes it in its own
// namespace: the same group can be in the root of the shared datastore.
describe("SnapshotTable — remove a group", () => {
  it("sends the group and its namespace", async () => {
    vi.mocked(apiClient.delete).mockResolvedValue({ status: "deleted" });
    const user = setupUser();
    renderTable([{ ...snapshot(1700000000), ns: "ns01" }], { canDelete: true });
    await user.click(
      screen.getByRole("button", { name: "Actions for group vm/121" }),
    );
    await user.click(
      await screen.findByRole("menuitem", { name: "Remove group" }),
    );

    const dialog = within(await screen.findByRole("alertdialog"));
    await user.type(dialog.getByLabelText("Type vm/121 to confirm"), "vm/121");
    await user.click(dialog.getByRole("button", { name: "Remove group" }));
    await waitFor(() => {
      expect(apiClient.delete).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/pbs-1/datastores/datastore01/groups",
        { ns: "ns01", backup_type: "vm", backup_id: "121" },
      );
    });
  });
});

// PBS's Verify All sends the namespace, the depth and Skip Verified with its
// days, as its dialog holds them (window/VerifyAll.js).
describe("SnapshotTable — verify all", () => {
  it("sends ns, max_depth, ignore_verified and outdated_after", async () => {
    vi.mocked(apiClient.post).mockResolvedValue({
      upid: "UPID:pbs-01:00000001:00000001:00000000:66F00000:verify:datastore01:nexara@pbs!token01:",
    });
    const user = setupUser();
    renderTable([{ ...snapshot(1700000000), ns: "ns01" }], { canManage: true });
    await user.selectOptions(
      screen.getByRole("combobox", { name: "Datastore" }),
      "datastore01",
    );
    await user.selectOptions(
      screen.getByRole("combobox", { name: "Namespace" }),
      "ns01",
    );
    await user.click(screen.getByRole("button", { name: "Verify all" }));

    const dialog = within(await screen.findByRole("dialog"));
    await user.type(dialog.getByLabelText("Max. depth"), "0");
    await user.click(dialog.getByRole("button", { name: "Verify" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/pbs-1/datastores/datastore01/verify",
        { ns: "ns01", max_depth: 0, ignore_verified: true, outdated_after: 30 },
      );
    });
  });
});

// A PBS is never sent a parameter it lacks: prune-datastore's max-depth came
// in 2.2.2, verify's ns and max-depth with namespaces in 2.2.
describe("SnapshotTable — the PBS's version", () => {
  it.each([
    ["Prune all", "2.2", "1", "Recursive"],
    ["Verify all", "2.1", "10", "Max. depth"],
  ])(
    "%s on PBS %s.%s offers no %s",
    async (button, version, release, field) => {
      vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
        Promise.resolve(
          String(path).endsWith("/node-status")
            ? {
                version,
                release,
                repoid: "",
                status: null,
                status_refused: true,
              }
            : undefined,
        ),
      );
      const user = setupUser();
      renderTable([snapshot(1700000000)], { canManage: true });
      await user.selectOptions(
        screen.getByRole("combobox", { name: "Datastore" }),
        "datastore01",
      );
      await user.click(screen.getByRole("button", { name: button }));

      const dialog = within(await screen.findByRole("dialog"));
      await waitFor(() => {
        expect(dialog.queryByLabelText(field)).not.toBeInTheDocument();
      });
    },
  );
});
