import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { PBSPowerActions } from "./PBSPowerActions";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const RUNNING = (n: number) =>
  Array.from({ length: n }, (_, i) => ({
    upid: `UPID:pbs01:0000000${String(i)}:00000001:00000002:6553F100:backup:datastore01:alice@pbs:`,
    node: "pbs01",
    pid: i,
    starttime: 1_700_000_000,
    worker_type: "backup",
    user: "alice@pbs",
  }));

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("manage:pbs", "view:pbs");
  vi.mocked(apiClient.get).mockRejectedValue(new Error("no probe"));
  vi.mocked(apiClient.post).mockResolvedValue({ status: "ok" });
});

describe("PBSPowerActions", () => {
  it.each([
    {
      item: "Reboot",
      command: "reboot",
      note: "Tasks running on it are aborted",
    },
    {
      item: "Shut down",
      command: "shutdown",
      note: "Nexara cannot start it again",
    },
  ])(
    "$item states the consequence and the running tasks, then posts",
    async ({ item, command, note }) => {
      vi.mocked(apiClient.list).mockImplementation((path) =>
        Promise.resolve(
          path.endsWith("/pve-storages")
            ? [{ cluster_id: "c1", cluster: "cluster01", storage: "store01" }]
            : RUNNING(3),
        ),
      );
      const user = setupUser();
      renderWithProviders(<PBSPowerActions pbsId="p1" />);

      await user.click(screen.getByRole("button", { name: "Power" }));
      await user.click(await screen.findByRole("menuitem", { name: item }));
      const dialog = await screen.findByRole("alertdialog");
      expect(dialog).toHaveTextContent(note);
      expect(
        await screen.findByText("3 tasks are running on it."),
      ).toBeInTheDocument();
      expect(
        screen.getByText(
          "Proxmox VE storages that read it: store01 (cluster01).",
        ),
      ).toBeInTheDocument();

      await user.click(screen.getByRole("button", { name: item }));
      expect(vi.mocked(apiClient.post)).toHaveBeenCalledWith(
        `/api/v1/pbs-servers/p1/${command}`,
      );
    },
  );
});
