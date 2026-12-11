import { afterEach, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { stubApi } from "@/test/fetch-stub";
import { BackupJobDetailDialog } from "./BackupJobDetailDialog";

afterEach(() => {
  vi.unstubAllGlobals();
});

// A disk the backup leaves out shows Proxmox's reason beside its guest, and
// the search narrows the tree to what matches.
it("lists a job's guests and disks with Proxmox's reasons", async () => {
  const api = stubApi({
    "/api/v1/clusters/c1/backup-jobs/backup-1/included-volumes": {
      children: [
        {
          id: 101,
          type: "qemu",
          name: "linux01",
          children: [
            {
              id: "scsi0",
              name: "store01:vm-101-disk-0",
              included: true,
              reason: "backup=yes",
            },
            {
              id: "scsi1",
              name: "store01:vm-101-disk-1",
              included: false,
              reason: "backup=no",
            },
          ],
        },
        { id: 109, type: "unknown" },
      ],
    },
  });
  const user = setupUser();
  renderWithProviders(
    <BackupJobDetailDialog clusterId="c1" jobId="backup-1" />,
  );

  await user.click(screen.getByRole("button", { name: "Job detail" }));
  const dialog = await screen.findByRole("dialog");
  const row = (
    await within(dialog).findByText("store01:vm-101-disk-1", { exact: false })
  ).closest("tr");
  expect(row).not.toBeNull();
  expect(within(row as HTMLElement).getByText("Excluded")).toBeInTheDocument();
  expect(within(row as HTMLElement).getByText("Disabled")).toBeInTheDocument();
  expect(within(dialog).getByText("109")).toBeInTheDocument();
  expect(within(dialog).queryByText("backup=yes")).not.toBeInTheDocument();

  await user.type(
    within(dialog).getByLabelText("Search guests and disks"),
    "disk-0",
  );
  expect(within(dialog).queryByText("109")).not.toBeInTheDocument();
  expect(
    within(dialog).queryByText("store01:vm-101-disk-1", { exact: false }),
  ).not.toBeInTheDocument();
  // A guest removed from the cluster is found by the type its row shows.
  await user.clear(within(dialog).getByLabelText("Search guests and disks"));
  await user.type(
    within(dialog).getByLabelText("Search guests and disks"),
    "Removed",
  );
  expect(within(dialog).getByText("109")).toBeInTheDocument();
  expect(api.sent).toEqual([
    "GET /api/v1/clusters/c1/backup-jobs/backup-1/included-volumes",
  ]);
});

// A job still in vzdump.cron has a "<digest>:<counter>" id, whose colon the
// server's job-id route takes literally and answers 400 when it arrives as %3A.
it("sends a legacy job id with its colon", async () => {
  const api = stubApi({
    "/api/v1/clusters/c1/backup-jobs/0f1e2d:1/included-volumes": {
      children: [],
    },
  });
  const user = setupUser();
  renderWithProviders(
    <BackupJobDetailDialog clusterId="c1" jobId="0f1e2d:1" />,
  );
  await user.click(screen.getByRole("button", { name: "Job detail" }));
  await screen.findByRole("dialog");
  expect(api.sent).toEqual([
    "GET /api/v1/clusters/c1/backup-jobs/0f1e2d:1/included-volumes",
  ]);
});
