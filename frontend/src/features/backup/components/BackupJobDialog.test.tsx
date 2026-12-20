import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { grantPermissions } from "@/test/permissions";
import { BackupJobDialog } from "./BackupJobDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const mockedGet = vi.mocked(apiClient.get);
const mockedList = vi.mocked(apiClient.list);
const mockedPost = vi.mocked(apiClient.post);
const mockedPut = vi.mocked(apiClient.put);

// Everything the form sends that isn't the guest selection under test.
const commonFields = {
  enabled: 1,
  schedule: "02:00",
  storage: "pbs-store",
  node: "",
  mode: "snapshot",
  compress: "zstd",
  comment: "",
};
// A new job also gets Proxmox's own notes default.
const createFields = { ...commonFields, "notes-template": "{{guestname}}" };

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("manage:backup", "delete:backup");
  mockedGet.mockResolvedValue({ id: "cluster-1", pve_version: "9.2" });
  mockedList.mockImplementation((path: string) => {
    if (path.endsWith("/storage")) {
      return Promise.resolve([
        {
          id: "s1",
          storage: "pbs-store",
          type: "pbs",
          content: "backup",
          enabled: true,
          avail: 1024,
        },
        // Not a backup target: must not be offered, and must not defeat the
        // single-candidate preselect.
        {
          id: "s2",
          storage: "local-lvm",
          type: "lvmthin",
          content: "images,rootdir",
          enabled: true,
          avail: 2048,
        },
      ] as never);
    }
    if (path.endsWith("/nodes")) {
      return Promise.resolve([
        { id: "n1", name: "pve1", pve_version: "pve-manager/9.2.30/abc" },
      ] as never);
    }
    if (path.endsWith("/vms")) {
      return Promise.resolve([
        { id: "v1", vmid: 101, name: "web", type: "qemu", node_id: "n1" },
        { id: "v2", vmid: 102, name: "db", type: "lxc", node_id: "n1" },
      ] as never);
    }
    return Promise.resolve([] as never);
  });
  mockedPost.mockResolvedValue({});
  mockedPut.mockResolvedValue({});
});

async function openCreate() {
  const user = userEvent.setup();
  renderWithProviders(<BackupJobDialog clusterId="cluster-1" />);
  await user.click(screen.getByRole("button", { name: /Add Schedule/i }));
  // The lone backup-capable storage is filled in for us.
  await screen.findByText("pbs-store");
  return user;
}

function submitButton(name: RegExp) {
  return within(screen.getByRole("dialog")).getByRole("button", { name });
}

// The picker is disabled until the cluster's guests have loaded.
async function openGuestPicker(
  user: ReturnType<typeof userEvent.setup>,
  label: string,
) {
  const picker = await screen.findByRole("combobox", { name: label });
  await waitFor(() => {
    expect(picker).toBeEnabled();
  });
  await user.click(picker);
}

async function pickOption(
  user: ReturnType<typeof userEvent.setup>,
  selectName: string,
  optionName: string | RegExp,
) {
  await user.click(screen.getByRole("combobox", { name: selectName }));
  await user.click(await screen.findByRole("option", { name: optionName }));
}

describe("BackupJobDialog", () => {
  // Pruning needs delete:backup: without it a new job keeps all backups and
  // its retention is locked, with the reason beside it.
  it("starts a new job at Keep all, locked, without delete:backup", async () => {
    grantPermissions("manage:backup");
    const user = await openCreate();
    await user.click(screen.getByRole("tab", { name: "Retention" }));
    expect(screen.getByLabelText("Keep all backups")).toBeChecked();
    expect(screen.getByLabelText("Keep all backups")).toBeDisabled();
    expect(
      screen.getByText(/needs the delete:backup permission/),
    ).toBeInTheDocument();
    await user.click(submitButton(/^Create$/));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledWith(
        expect.any(String),
        expect.objectContaining({ "prune-backups": "keep-all=1" }),
      );
    });
  });

  it("creates an all-guests job with the default daily schedule", async () => {
    const user = await openCreate();
    await user.click(submitButton(/^Create$/));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    // all=1 is what makes PVE treat this as an every-guest job; an empty vmid
    // is not the same thing and the job would back up nothing.
    expect(mockedPost).toHaveBeenCalledWith(
      "/api/v1/clusters/cluster-1/backup-jobs",
      { ...createFields, all: 1 },
    );
  });

  it("sends the picked VMIDs when scoped to selected guests", async () => {
    const user = await openCreate();
    await pickOption(user, "Guests", "Selected guests");

    expect(submitButton(/^Create$/)).toBeDisabled();
    await openGuestPicker(user, "Included guests");
    await user.click(await screen.findByRole("option", { name: /102 db/ }));
    await user.click(await screen.findByRole("option", { name: /101 web/ }));
    await user.keyboard("{Escape}");

    await user.click(submitButton(/^Create$/));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    // Sorted numerically, not by click order.
    expect(mockedPost).toHaveBeenCalledWith(
      "/api/v1/clusters/cluster-1/backup-jobs",
      { ...createFields, vmid: "101,102" },
    );
  });

  it("pairs an exclusion list with all=1", async () => {
    const user = await openCreate();
    await pickOption(user, "Guests", "All except selected");
    await openGuestPicker(user, "Excluded guests");
    await user.click(await screen.findByRole("option", { name: /101 web/ }));
    await user.keyboard("{Escape}");

    await user.click(submitButton(/^Create$/));
    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost).toHaveBeenCalledWith(
      "/api/v1/clusters/cluster-1/backup-jobs",
      { ...createFields, all: 1, exclude: "101" },
    );
  });

  it("builds a weekly schedule from the day and time controls", async () => {
    const user = await openCreate();
    await user.click(screen.getByRole("button", { name: "Weekly" }));
    await user.click(screen.getByRole("button", { name: "Sat" }));
    // "sun" is the weekly default, so Sat+Sun are now selected.
    await pickOption(user, "Hour", "23");

    expect(screen.getByText("Every Sat and Sun at 23:00")).toBeInTheDocument();
    await user.click(submitButton(/^Create$/));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost).toHaveBeenCalledWith(
      "/api/v1/clusters/cluster-1/backup-jobs",
      { ...createFields, schedule: "sat,sun 23:00", all: 1 },
    );
  });

  it("reopens an existing job in the mode it was saved with", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <BackupJobDialog
        clusterId="cluster-1"
        open
        onOpenChange={() => undefined}
        job={{
          id: "backup-1",
          type: "vzdump",
          schedule: "mon..fri 22:30",
          storage: "pbs-store",
          vmid: "102",
          mode: "stop",
          compress: "zstd",
          enabled: 1,
        }}
      />,
    );

    // Schedule parsed back into the builder rather than left as raw text.
    expect(
      await screen.findByText("Every Mon, Tue, Wed, Thu and Fri at 22:30"),
    ).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Guests" })).toHaveTextContent(
      "Selected guests",
    );
    expect(screen.getByText("1 guest selected")).toBeInTheDocument();

    await user.click(submitButton(/^Update$/));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalledTimes(1);
    });
    expect(mockedPut).toHaveBeenCalledWith(
      "/api/v1/clusters/cluster-1/backup-jobs/backup-1",
      {
        enabled: 1,
        schedule: "mon..fri 22:30",
        storage: "pbs-store",
        node: "",
        mode: "stop",
        compress: "zstd",
        comment: "",
        vmid: "102",
      },
    );
  });

  it("keeps a disabled job disabled", async () => {
    // PVE reports a disabled job as enabled=0; treating that as "not set" used
    // to re-enable the job on the next save.
    const user = userEvent.setup();
    renderWithProviders(
      <BackupJobDialog
        clusterId="cluster-1"
        open
        onOpenChange={() => undefined}
        job={{
          id: "backup-1",
          type: "vzdump",
          schedule: "02:00",
          storage: "pbs-store",
          all: 1,
          enabled: 0,
        }}
      />,
    );

    const enabled = await screen.findByRole("checkbox", { name: "Enabled" });
    expect(enabled).not.toBeChecked();

    await user.click(submitButton(/^Update$/));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalledTimes(1);
    });
    expect(mockedPut).toHaveBeenCalledWith(
      "/api/v1/clusters/cluster-1/backup-jobs/backup-1",
      { ...commonFields, enabled: 0, all: 1 },
    );
  });

  it("opens a job with an exclusion list in exclude mode", async () => {
    renderWithProviders(
      <BackupJobDialog
        clusterId="cluster-1"
        open
        onOpenChange={() => undefined}
        job={{
          id: "backup-1",
          type: "vzdump",
          schedule: "02:00",
          storage: "pbs-store",
          all: 1,
          exclude: "101",
          enabled: 1,
        }}
      />,
    );

    expect(
      await screen.findByRole("combobox", { name: "Guests" }),
    ).toHaveTextContent("All except selected");
    expect(screen.getByText("1 guest selected")).toBeInTheDocument();
  });

  // The options tabs feed the same body as the General tab: a value set on
  // two of them reaches the create, and one emptied on an update is cleared.
  it("creates a job with options from the other tabs", async () => {
    const user = await openCreate();
    await user.click(screen.getByRole("tab", { name: "Retention" }));
    await user.type(screen.getByLabelText("Keep last"), "7");
    await user.click(screen.getByRole("tab", { name: "Advanced" }));
    await user.type(screen.getByLabelText("Bandwidth limit (KiB/s)"), "0");
    await user.click(submitButton(/^Create$/));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    expect(mockedPost).toHaveBeenCalledWith(
      "/api/v1/clusters/cluster-1/backup-jobs",
      { ...createFields, all: 1, "prune-backups": "keep-last=7", bwlimit: 0 },
    );
  });

  it("shows a job's options and clears the one emptied", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <BackupJobDialog
        clusterId="cluster-1"
        open
        onOpenChange={() => undefined}
        job={{
          id: "backup-1",
          type: "vzdump",
          schedule: "02:00",
          storage: "pbs-store",
          all: 1,
          enabled: 1,
          mode: "snapshot",
          compress: "zstd",
          "prune-backups": { "keep-daily": "7" },
          "notes-template": "{{guestname}}\\n{{vmid}}",
        }}
      />,
    );

    await user.click(await screen.findByRole("tab", { name: "Note Template" }));
    expect(screen.getByLabelText("Backup notes")).toHaveValue(
      "{{guestname}}\n{{vmid}}",
    );
    await user.click(screen.getByRole("tab", { name: "Retention" }));
    await user.clear(screen.getByLabelText("Keep daily"));
    await user.click(submitButton(/^Update$/));

    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalledTimes(1);
    });
    expect(mockedPut).toHaveBeenCalledWith(
      "/api/v1/clusters/cluster-1/backup-jobs/backup-1",
      { ...commonFields, all: 1, delete: ["prune-backups"] },
    );
  });

  // The Note Template tab warns while the notes use {{uid}} and a node is
  // older than pve-manager 9.2.33 (this cluster's runs 9.2.30), and not once
  // they do not; the cases are notesUidFailsSomewhere's, in the lib's test.
  it("warns that notes using {{uid}} fail on an older node", async () => {
    const user = await openCreate();
    await user.click(screen.getByRole("tab", { name: "Note Template" }));
    const notes = screen.getByLabelText("Backup notes");
    const warning = /older than pve-manager 9\.2\.33 fail/;
    await user.clear(notes);
    await user.click(notes);
    await user.paste("{{uid}}");
    expect(await screen.findByText(warning)).toBeInTheDocument();
    await user.clear(notes);
    await user.paste("{{vmid}}");
    expect(screen.queryByText(warning)).not.toBeInTheDocument();
  });

  it("surfaces the API error instead of closing silently", async () => {
    mockedPost.mockRejectedValue(new Error("schedule: invalid calendar event"));
    const user = await openCreate();
    await user.click(submitButton(/^Create$/));

    expect(
      await screen.findByText("schedule: invalid calendar event"),
    ).toBeInTheDocument();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });
});
