import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions, grantScopedPermissions } from "@/test/permissions";
import { usePreferencesStore } from "@/stores/preferences-store";
import { SHOW_MORE_FIRST } from "@/hooks/useShowMore";
import { formatExactDate } from "@/lib/format";
import { BackupPanel } from "./BackupPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const SNAPSHOT = {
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
  ns: "",
};

// PBS groups snapshots by VMID alone: the panel asks for its own cluster's,
// which the server filters by the cluster's PBS storages, and says what it
// cannot tell apart.
describe("BackupPanel", () => {
  beforeEach(() => {
    grantPermissions("manage:backup", "delete:backup");
    usePreferencesStore.getState().setPreferences({ dateDisplay: "auto" });
  });

  // The Latest stat writes its time in the Date format, as the rows do (its
  // own "Nd ago" once ignored the setting), and in a stat's width: a date.
  it("writes the Latest stat in the Date format", async () => {
    usePreferencesStore.getState().setPreferences({ dateDisplay: "iso" });
    vi.mocked(apiClient.get).mockResolvedValue({
      items: [SNAPSHOT],
      total: 1,
      storage_unread: false,
    });
    vi.mocked(apiClient.list).mockResolvedValue([]);
    renderWithProviders(
      <BackupPanel vmid={101} clusterId="c1" nodeName="pve-01" kind="vm" />,
    );
    const label = await screen.findByText("Latest");
    expect(label.nextElementSibling).toHaveTextContent(
      new RegExp(`^${formatExactDate(SNAPSHOT.backup_time * 1000)} \\(`),
    );
  });

  // The tab offered Restore and Delete backup whatever the role.
  it.each([
    [[], false, false],
    [["manage:backup"], true, false],
    [["manage:backup", "delete:backup"], true, true],
  ])(
    "with %j offers Restore: %s, Delete backup: %s",
    async (permissions, manage, del) => {
      grantPermissions(...permissions);
      vi.mocked(apiClient.get).mockResolvedValue({
        items: [SNAPSHOT],
        total: 1,
        storage_unread: false,
      });
      vi.mocked(apiClient.list).mockResolvedValue([]);
      renderWithProviders(
        <BackupPanel vmid={101} clusterId="c1" nodeName="pve-01" kind="vm" />,
      );
      expect(await screen.findByText("datastore01")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: /^Restore/ }) !== null).toBe(
        manage,
      );
      expect(
        screen.queryByRole("button", { name: "Delete backup" }) !== null,
      ).toBe(del);
      // A role with none of them keeps no empty Actions column.
      expect(
        screen.queryByRole("columnheader", { name: "Actions" }) !== null,
      ).toBe(manage || del);
    },
  );

  // A newer backup pushes the last row shown under the fold. It stays mounted,
  // so a restore dialog open on it is not closed.
  it("shows the newest snapshots, and keeps a row the fold takes mounted", async () => {
    const serve = (count: number) => {
      vi.mocked(apiClient.get).mockResolvedValue({
        items: Array.from({ length: count }, (_, i) => ({
          ...SNAPSHOT,
          id: `s${String(i)}`,
          backup_time: SNAPSHOT.backup_time + i * 86400,
        })),
        total: count,
        storage_unread: false,
      });
    };
    serve(SHOW_MORE_FIRST + 2);
    vi.mocked(apiClient.list).mockResolvedValue([]);
    const { queryClient } = renderWithProviders(
      <BackupPanel vmid={101} clusterId="c1" nodeName="pve-01" kind="vm" />,
    );
    await screen.findByRole("button", { name: "Show 2 more" });
    // The header row, then the newest snapshots.
    const rows = screen.getAllByRole("row");
    expect(rows).toHaveLength(SHOW_MORE_FIRST + 1);

    serve(SHOW_MORE_FIRST + 3);
    await queryClient.invalidateQueries();
    await userEvent.click(
      await screen.findByRole("button", { name: "Show 3 more" }),
    );
    expect(screen.getAllByRole("row")).toContain(rows[SHOW_MORE_FIRST]);
  });

  // A delete takes delete:backup on the PBS server's cluster, or across the
  // install for a server attached to none; a grant on one cluster showed it on
  // a standalone server's backups, and the delete answered 403.
  it("with delete:backup on one cluster offers Delete backup only where the server is attached", async () => {
    grantScopedPermissions({ onCluster: ["delete:backup"] });
    vi.mocked(apiClient.get).mockResolvedValue({
      items: [
        SNAPSHOT,
        {
          ...SNAPSHOT,
          id: "s2",
          pbs_server_id: "p2",
          datastore: "datastore02",
        },
      ],
      total: 2,
      storage_unread: false,
    });
    vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
      Promise.resolve(
        String(path) === "/api/v1/pbs-servers"
          ? [
              { id: "p1", cluster_id: "c1" },
              { id: "p2", cluster_id: null },
            ]
          : [],
      ),
    );
    renderWithProviders(
      <BackupPanel vmid={101} clusterId="c1" nodeName="pve-01" kind="vm" />,
    );
    // The attached server's Delete shows once the server list has arrived.
    const attached = (await screen.findByText("datastore01")).closest("tr");
    expect(
      await within(attached as HTMLElement).findByRole("button", {
        name: "Delete backup",
      }),
    ).toBeInTheDocument();
    const standalone = screen.getByText("datastore02").closest("tr");
    expect(
      within(standalone as HTMLElement).queryByRole("button", {
        name: "Delete backup",
      }),
    ).toBeNull();
  });

  // PBS deletes from the root namespace unless told another: a snapshot of
  // the same name there would go instead.
  it("deletes a snapshot in a namespace from that namespace", async () => {
    vi.mocked(apiClient.get).mockResolvedValue({
      items: [{ ...SNAPSHOT, ns: "ns01" }],
      total: 1,
      storage_unread: false,
    });
    vi.mocked(apiClient.list).mockResolvedValue([]);
    vi.mocked(apiClient.delete).mockResolvedValue({ status: "deleted" });
    renderWithProviders(
      <BackupPanel vmid={101} clusterId="c1" nodeName="pve-01" kind="vm" />,
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Delete backup" }),
    );
    await userEvent.click(
      within(await screen.findByRole("dialog")).getByRole("button", {
        name: "Delete",
      }),
    );
    await waitFor(() => {
      expect(vi.mocked(apiClient.delete)).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/datastores/datastore01/snapshots",
        {
          ns: "ns01",
          backup_type: "vm",
          backup_id: "101",
          backup_time: 1700000000,
        },
      );
    });
  });

  // With the cluster's storages unread, the server filters by its last reading
  // and says so; the panel says that instead, and offers no delete or restore.
  it.each([
    [false, /PBS cannot tell them apart/],
    [true, /read-only until it answers/],
  ])(
    "lists this cluster's snapshots (storages unread: %s), with its note",
    async (unread, note) => {
      // The snapshot list alone; the storage and cluster lists the dialogs read are empty.
      vi.mocked(apiClient.get).mockImplementation((path: string) =>
        path.includes("/pbs-snapshots")
          ? Promise.resolve({
              items: [SNAPSHOT],
              total: 1,
              storage_unread: unread,
            })
          : Promise.reject(new Error(`unexpected GET ${path}`)),
      );
      vi.mocked(apiClient.list).mockResolvedValue([]);
      renderWithProviders(
        <BackupPanel vmid={101} clusterId="c1" nodeName="pve-01" kind="vm" />,
      );

      expect(await screen.findByText(note)).toBeInTheDocument();
      expect(screen.getByText("datastore01")).toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: "Delete backup" }) === null,
      ).toBe(unread);
      expect(vi.mocked(apiClient.get)).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/pbs-snapshots?backup_id=101",
      );
    },
  );
});
