import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { deferred } from "@/test/fake-server";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { grantPermissions } from "@/test/permissions";
import { ContainerResourcesPanel } from "./ContainerResourcesPanel";

// The transport is mocked rather than the hooks, so the real resize hook and the
// task banner's status read run: ContainerResourcesPanel.test.tsx replaces the
// hooks, and a vi.mock applies to a whole file.
vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const CLUSTER = "c0000000-0000-4000-8000-000000000001";
const CT = "d0000000-0000-4000-8000-000000000002";
const CONFIG_URL = `/api/v1/clusters/${CLUSTER}/containers/${CT}/config`;
const UPID =
  "UPID:pve-01:00001234:0001ABCD:65000000:resize:101:nexara@pve!token01:";
const LVEXTEND_FAILED =
  "command 'lvextend -L 9437184k vg01/vm-101-disk-0' failed: exit code 5";

// Perl's bare `warn` in the resize worker: no WARN: prefix, and the task ends OK.
const RESIZE2FS_WARNING =
  "Failed to update the container's filesystem: command 'resize2fs' failed";

beforeEach(() => {
  vi.resetAllMocks();
  grantPermissions("manage:container", "execute:container");
  vi.mocked(apiClient.list).mockResolvedValue([]);
});

// A container's resize is pve-container's resize task: "Resized" waits for it to
// end well, a failed one keeps its banner with Proxmox's error, and the config is
// read again once it has ended, when the new size is in it.
describe("ContainerResourcesPanel resize", () => {
  it.each([
    ["OK", [], "Resized", true],
    ["OK", [RESIZE2FS_WARNING], RESIZE2FS_WARNING, false],
    [LVEXTEND_FAILED, [], `Task failed: ${LVEXTEND_FAILED}`, false],
  ])(
    "follows the resize task ending %s",
    async (exitStatus, log, said, resized) => {
      // A good end reads the log: a resize2fs warning is shown, not "Resized".
      vi.mocked(apiClient.list).mockResolvedValue(
        log.map((t, n) => ({ n, t })),
      );
      const task = deferred<unknown>();
      let configReads = 0;
      vi.mocked(apiClient.get).mockImplementation((path: string) => {
        if (path === CONFIG_URL) {
          configReads += 1;
          return Promise.resolve({
            hostname: "linux01",
            cores: 2,
            memory: 1024,
            rootfs: "store01:vm-101-disk-0,size=8G",
          });
        }
        if (path.startsWith(`/api/v1/clusters/${CLUSTER}/tasks/`)) {
          return task.promise;
        }
        return Promise.reject(new Error(`unexpected GET ${path}`));
      });
      vi.mocked(apiClient.post).mockResolvedValue({
        upid: UPID,
        status: "dispatched",
      });
      const user = setupUser();
      renderWithProviders(
        <ContainerResourcesPanel
          clusterId={CLUSTER}
          ctId={CT}
          ctStatus="stopped"
          nodeName="pve-01"
        />,
      );

      await user.click(
        await screen.findByRole("button", { name: "Edit rootfs" }),
      );
      fill(screen.getByRole("textbox", { name: "Resize to" }), "+1G");
      await user.click(screen.getByRole("button", { name: "Resize" }));
      expect(await screen.findByText("Task running…")).toBeVisible();
      expect(screen.queryByText("Resized")).toBeNull();
      const readsWhileRunning = configReads;

      task.resolve({
        status: "stopped",
        exit_status: exitStatus,
        type: "resize",
        upid: UPID,
        node: "pve-01",
        pid: 4660,
        start_time: 1694498816,
      });
      expect(await screen.findByText(said)).toBeVisible();
      expect(screen.queryByText("Resized") !== null).toBe(resized);
      if (log.length > 0) {
        expect(screen.getByText("Resized, with a warning:")).toBeVisible();
      }
      await waitFor(() => {
        expect(configReads).toBeGreaterThan(readsWhileRunning);
      });
      expect(apiClient.post).toHaveBeenCalledWith(
        `/api/v1/clusters/${CLUSTER}/containers/${CT}/disks/resize`,
        { disk: "rootfs", size: "+1G" },
      );
    },
  );
});
