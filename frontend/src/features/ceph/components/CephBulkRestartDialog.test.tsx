import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { CephBulkRestartButton } from "./CephBulkRestartDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const CLUSTER = "/api/v1/clusters/c1/ceph/restart-bulk";

// Mocks the reads the dialog makes. `checks` are Ceph's health checks as the
// status carries them; `osds` the OSD list.
function serve(opts: {
  version: string;
  severity?: string;
  muted?: boolean;
  noBlocks?: boolean;
  osds?: { id: number; host: string }[];
}) {
  vi.mocked(apiClient.list).mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith("/ceph/osds")
        ? (opts.osds ?? [])
        : [{ name: "pve-01", pve_version: opts.version }],
    ),
  );
  vi.mocked(apiClient.get).mockImplementation((path: string) => {
    if (path.endsWith("/ceph/status"))
      return Promise.resolve({
        health: {
          status: "HEALTH_WARN",
          checks:
            opts.severity === undefined
              ? []
              : [
                  {
                    type: "PG_DEGRADED",
                    severity: opts.severity,
                    message: "m",
                    detail: [],
                    muted: opts.muted === true,
                    ...(opts.noBlocks === true
                      ? {}
                      : { blocks_restart: { mon: true } }),
                  },
                ],
        },
      });
    if (path.endsWith("/ceph/flags"))
      return Promise.resolve({ flags: [], rolling_update_running: false });
    return Promise.resolve([]);
  });
  vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:x" });
}

async function open(type: "mon" | "osd" = "mon") {
  const user = setupUser();
  renderWithProviders(<CephBulkRestartButton clusterId="c1" type={type} />);
  await user.click(await screen.findByRole("button", { name: "Restart all" }));
  return user;
}

// 12.23: the button is offered from the floor and with manage:ceph; "all nodes"
// takes the cluster route with only what was ticked; Force is offered for a
// HEALTH_WARN blocker but not for a HEALTH_ERR one, which only a dry run passes.
describe("CephBulkRestartDialog", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    grantPermissions("view:ceph", "manage:ceph");
  });

  it.each([
    { name: "a node below the floor", version: "9.2.4", perm: true },
    { name: "no manage:ceph", version: "9.2.5", perm: false },
  ])("is not offered for $name", async ({ version, perm }) => {
    if (!perm) grantPermissions("view:ceph");
    serve({ version });
    renderWithProviders(<CephBulkRestartButton clusterId="c1" type="mon" />);
    await waitFor(() => {
      expect(apiClient.list).toHaveBeenCalled();
    });
    expect(screen.queryByRole("button", { name: "Restart all" })).toBeNull();
  });

  it("sends a dry run of every monitor to the cluster route", async () => {
    serve({ version: "9.2.5" });
    const user = await open();
    await user.click(screen.getByRole("checkbox", { name: /Dry run/ }));
    await user.click(screen.getByRole("button", { name: "Run dry run" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(CLUSTER, {
        service_type: "mon",
        dry_run: true,
      });
    });
  });

  it("asks for Force on a warning and offers none on an error", async () => {
    serve({ version: "9.2.5", severity: "HEALTH_WARN" });
    const user = await open();
    const restart = screen.getByRole("button", { name: "Restart" });
    await screen.findByText(/PG_DEGRADED/);
    expect(restart).toBeDisabled();
    await user.click(screen.getByRole("checkbox", { name: /Force/ }));
    await user.click(restart);
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(CLUSTER, {
        service_type: "mon",
        dry_run: false,
        force: true,
      });
    });
  });

  it("offers no Force past a HEALTH_ERR blocker", async () => {
    serve({ version: "9.2.5", severity: "HEALTH_ERR" });
    await open();
    await screen.findByText(/cannot be forced past/);
    expect(screen.queryByRole("checkbox", { name: /Force/ })).toBeNull();
    expect(screen.getByRole("button", { name: "Restart" })).toBeDisabled();
  });

  it("still counts a muted check that blocks", async () => {
    serve({ version: "9.2.5", severity: "HEALTH_WARN", muted: true });
    await open();
    await screen.findByText(/PG_DEGRADED/);
    expect(screen.getByRole("button", { name: "Restart" })).toBeDisabled();
  });

  it("does not offer Force when the checks carry no blocks-restart", async () => {
    serve({ version: "9.2.5", severity: "HEALTH_WARN", noBlocks: true });
    await open();
    await screen.findByText(/health could not be judged/);
    expect(screen.queryByRole("checkbox", { name: /Force/ })).toBeNull();
  });

  it("starts on the first node hosting OSDs and sends that node's route", async () => {
    serve({
      version: "9.2.5",
      osds: [
        { id: 0, host: "pve-02" },
        { id: 1, host: "pve-02" },
        { id: 2, host: "pve-01" },
      ],
    });
    const user = await open("osd");
    expect(await screen.findByText("Affected OSDs: 1")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Restart" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/ceph/nodes/pve-01/restart-bulk",
        { dry_run: false },
      );
    });
  });
});
