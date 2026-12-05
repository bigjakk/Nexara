import { describe, expect, it, vi, beforeEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { NodeUpdatePanel } from "./NodeUpdatePanel";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import type { AptPackage } from "@/types/api";

const CLUSTER = "cccccccc-0000-0000-0000-000000000001";
const NODE = "pve-01";
const PACKAGES_PATH = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}/packages`;
const SSH_PATH = `/api/v1/clusters/${CLUSTER}/ssh-credentials/configured`;

const listMock = vi.fn();
const getMock = vi.fn();
const postMock = vi.fn();

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock({
    list: (path: string) => listMock(path) as unknown,
    get: (path: string) => getMock(path) as unknown,
    post: (path: string, body: unknown) => postMock(path, body) as unknown,
  }),
);

// The resources the user may manage.
let granted = new Set<string>();
vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: (resource: string) => granted.has(resource) }),
}));

function pkg(name: string, overrides: Partial<AptPackage> = {}): AptPackage {
  return {
    Package: name,
    Title: `${name} package`,
    Description: "",
    Version: "2.0",
    OldVersion: "1.0",
    Priority: "optional",
    Section: "admin",
    Origin: "Debian",
    Arch: "amd64",
    ...overrides,
  };
}

function renderPanel(
  clusterPveVersion = "9.3",
  nodePveVersion = "pve-manager/9.3.1/0123abcd",
) {
  return renderWithProviders(
    <NodeUpdatePanel
      clusterId={CLUSTER}
      nodeName={NODE}
      clusterPveVersion={clusterPveVersion}
      nodePveVersion={nodePveVersion}
    />,
    { client: createTestQueryClient({ keepCache: true }) },
  );
}

/** Two pending packages and SSH configured — the state the button needs. */
function serveReady() {
  listMock.mockImplementation((path: string) =>
    path === PACKAGES_PATH
      ? Promise.resolve([pkg("pve-manager"), pkg("libc6")])
      : Promise.resolve([]),
  );
  getMock.mockImplementation((path: string) =>
    path === SSH_PATH
      ? Promise.resolve({ configured: true })
      : Promise.resolve(null),
  );
}

beforeEach(() => {
  listMock.mockReset();
  getMock.mockReset();
  postMock.mockReset();
  postMock.mockResolvedValue({ id: "job-1" });
  granted = new Set(["rolling_update", "ssh_credentials"]);
});

describe("NodeUpdatePanel", () => {
  it("lists the pending packages", async () => {
    serveReady();
    renderPanel();

    expect(await screen.findByText("pve-manager")).toBeInTheDocument();
    expect(screen.getByText("libc6")).toBeInTheDocument();
  });

  // As Proxmox's Updates grid (widget-toolkit node/APT.js): grouped by origin
  // with a count, the title as Description, and Show details adding the long
  // description (pve-manager PVE/API2/APT.pm: LongDesc less its first line).
  it("groups the packages by origin, and shows their details on request", async () => {
    serveReady();
    listMock.mockImplementation((path: string) =>
      Promise.resolve(
        path === PACKAGES_PATH
          ? [
              pkg("pve-manager", {
                Origin: "Proxmox",
                Description: "The management tools.",
              }),
              pkg("libc6", { Description: "The GNU C library." }),
              pkg("bash"),
            ]
          : [],
      ),
    );
    const user = userEvent.setup();
    renderPanel();

    expect(await screen.findByText("libc6 package")).toBeInTheDocument();
    expect(screen.getAllByText(/^Origin: /).map((e) => e.textContent)).toEqual(
      ["Origin: Debian (2 items)", "Origin: Proxmox (1 item)"],
    );
    expect(screen.queryByText("The GNU C library.")).toBeNull();

    await user.click(screen.getByRole("checkbox", { name: "Show details" }));
    expect(screen.getByText("The GNU C library.")).toBeInTheDocument();
  });

  // Disruptive: it runs apt on a live hypervisor. Nothing may be created on the
  // first click.
  it("confirms before creating anything", async () => {
    serveReady();
    renderPanel();

    await userEvent.click(
      await screen.findByRole("button", { name: /Update this node/ }),
    );

    expect(postMock).not.toHaveBeenCalled();
    expect(
      await screen.findByText(`Update ${NODE} in place?`),
    ).toBeInTheDocument();
  });

  /**
   * THE POINT OF THE FEATURE. drain_guests must be false and the job must name
   * exactly this node.
   *
   * If drain_guests went out true (or was dropped, which the server reads as
   * true) the orchestrator would migrate every guest off the node first — and
   * on a single-node cluster it would not even get that far: the drain fails
   * with "no available target nodes for migration". Either way the button
   * silently does something other than what its dialog just promised.
   */
  it("creates an in-place job for this node alone", async () => {
    serveReady();
    renderPanel();

    await userEvent.click(
      await screen.findByRole("button", { name: /Update this node/ }),
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Update in place" }),
    );

    await waitFor(() => {
      expect(postMock).toHaveBeenCalledWith(
        `/api/v1/clusters/${CLUSTER}/rolling-updates`,
        expect.objectContaining({
          nodes: [NODE],
          parallelism: 1,
          drain_guests: false,
          auto_upgrade: true,
          reboot_after_update: false,
        }),
      );
    });
  });

  it("starts the job it created", async () => {
    serveReady();
    renderPanel();

    await userEvent.click(
      await screen.findByRole("button", { name: /Update this node/ }),
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Update in place" }),
    );

    await waitFor(() => {
      expect(postMock).toHaveBeenCalledWith(
        `/api/v1/clusters/${CLUSTER}/rolling-updates/job-1/start`,
        undefined,
      );
    });
  });

  // The orphan-job regression: the panel sits in a Radix tab that unmounts it on a tab
  // switch, and TanStack drops per-call callbacks without listeners, so a start chained on the
  // create's onSuccess left the job created and never started. A pending job counts as active,
  // so every later rolling update on the cluster then refused (rolling-update-queries.ts).
  it("still starts the job when the panel unmounts mid-flight", async () => {
    serveReady();
    let releaseCreate: (v: { id: string }) => void = () => undefined;
    postMock.mockImplementationOnce(
      () =>
        new Promise<{ id: string }>((resolve) => {
          releaseCreate = resolve;
        }),
    );
    postMock.mockResolvedValue({ id: "job-1" });

    const view = renderPanel();
    await userEvent.click(
      await screen.findByRole("button", { name: /Update this node/ }),
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Update in place" }),
    );
    await waitFor(() => {
      expect(postMock).toHaveBeenCalledTimes(1);
    });

    // Operator switches away while the create is still in flight.
    view.unmount();
    releaseCreate({ id: "job-1" });

    await waitFor(() => {
      expect(postMock).toHaveBeenCalledWith(
        `/api/v1/clusters/${CLUSTER}/rolling-updates/job-1/start`,
        undefined,
      );
    });
  });

  // The upgrade runs over SSH. Offering the button without credentials would
  // produce a job that fails at the first node. Storing them takes
  // manage:ssh_credentials, so only its holder is pointed to Security.
  it.each([
    { roles: ["rolling_update", "ssh_credentials"], pointed: true },
    { roles: ["rolling_update"], pointed: false },
  ])(
    "disables the button when the cluster has no SSH credentials: $roles",
    async ({ roles, pointed }) => {
      granted = new Set(roles);
      listMock.mockResolvedValue([pkg("pve-manager")]);
      getMock.mockResolvedValue({ configured: false });
      renderPanel();

      expect(
        await screen.findByRole("button", { name: /Update this node/ }),
      ).toBeDisabled();
      expect(screen.getByText(/needs SSH credentials/)).toBeInTheDocument();
      expect(screen.queryByText(/Add them under/) !== null).toBe(pointed);
    },
  );

  /**
   * Treating a failed read as "not configured" would state something false
   * about the cluster and disable the button over it.
   */
  it("does not claim SSH is missing when it could not check", async () => {
    listMock.mockResolvedValue([pkg("pve-manager")]);
    getMock.mockRejectedValue(new Error("Insufficient permissions"));
    renderPanel();

    expect(
      await screen.findByRole("button", { name: /Update this node/ }),
    ).toBeEnabled();
    expect(screen.queryByText(/needs SSH credentials/)).not.toBeInTheDocument();
  });

  // A read still in flight is not "missing": the text flashed while it was.
  it("says nothing about SSH while it is still being read", async () => {
    listMock.mockResolvedValue([pkg("pve-manager")]);
    getMock.mockReturnValue(new Promise(() => undefined));
    renderPanel();

    expect(
      await screen.findByRole("button", { name: /Update this node/ }),
    ).not.toHaveAttribute("title");
    expect(screen.queryByText(/needs SSH credentials/)).not.toBeInTheDocument();
  });

  it("offers nothing to apply when the node is up to date", async () => {
    listMock.mockResolvedValue([]);
    getMock.mockResolvedValue({ cluster_id: CLUSTER });
    renderPanel();

    expect(await screen.findByText(/Up to date/)).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /Update this node/ }),
    ).not.toBeInTheDocument();
  });

  /**
   * A failed read must never render as "up to date". This badge is what an
   * operator reads before deciding a node is patched, and a token missing
   * Sys.Audit fails the read rather than returning an empty list.
   */
  it("does not report a failed read as up to date", async () => {
    listMock.mockRejectedValue(new Error("permission denied"));
    getMock.mockResolvedValue(null);
    renderPanel();

    expect(
      await screen.findByText(/Could not load pending updates/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Up to date/)).not.toBeInTheDocument();
  });

  // Proxmox's Updates has Refresh (apt-get update, a task) and a Changelog per
  // package for whoever holds Sys.Modify on the node: manage:rolling_update.
  it.each([
    { roles: ["rolling_update"], offered: true },
    { roles: [], offered: false },
  ])(
    "with $roles offers Refresh and Changelog: $offered",
    async ({ roles, offered }) => {
      granted = new Set(roles);
      serveReady();
      getMock.mockImplementation((path: string) =>
        Promise.resolve(
          path === SSH_PATH
            ? { configured: true }
            : path.startsWith(`${PACKAGES_PATH}/changelog?`)
              ? { changelog: "pve-manager (2.0) trixie; urgency=medium" }
              : null,
        ),
      );
      postMock.mockResolvedValue({ status: "ok", upid: "UPID:x" });
      renderPanel();
      await screen.findByText("pve-manager");

      const refresh = screen.queryByRole("button", { name: "Refresh" });
      const changelog = screen.queryByRole("button", {
        name: "Changelog of pve-manager",
      });
      expect([refresh !== null, changelog !== null]).toEqual([
        offered,
        offered,
      ]);
      if (!refresh || !changelog) return;
      await userEvent.click(refresh);
      await waitFor(() => {
        expect(postMock).toHaveBeenCalledWith(
          `${PACKAGES_PATH}/refresh`,
          undefined,
        );
      });
      await userEvent.click(changelog);
      expect(await screen.findByText(/urgency=medium/)).toBeInTheDocument();
    },
  );

  // All changelogs reads apt/update-changelogs, which Proxmox VE 9.2.31 brought:
  // an older node has no such call, in a 9.1 cluster or in one upgrading.
  it.each([
    { release: "9.3", node: "pve-manager/9.3.1/0123abcd", offered: true },
    { release: "9.2", node: "pve-manager/9.2.32/0123abcd", offered: true },
    { release: "9.1", node: "pve-manager/9.1.8/0123abcd", offered: false },
    { release: "9.3", node: "pve-manager/9.2.30/0123abcd", offered: false },
  ])(
    "on Proxmox VE $release, node $node, offers All changelogs: $offered",
    async ({ release, node, offered }) => {
      serveReady();
      listMock.mockImplementation((path: string) =>
        Promise.resolve(
          path === PACKAGES_PATH
            ? [pkg("pve-manager")]
            : path === `${PACKAGES_PATH}/changelogs`
              ? [
                  {
                    source: "pve-manager",
                    packages: [
                      {
                        package: "pve-manager",
                        action: "upgrade",
                        "old-version": "1.0",
                        "new-version": "2.0",
                      },
                    ],
                    entries: [
                      {
                        package: "pve-manager",
                        version: "2.0",
                        distributions: "trixie",
                        urgency: "medium",
                        changes: "  * the summary shows the node's notes",
                      },
                    ],
                  },
                ]
              : [],
        ),
      );
      renderPanel(release, node);
      await screen.findByText("pve-manager");

      const button = screen.queryByRole("button", { name: "All changelogs" });
      expect(button !== null).toBe(offered);
      if (!button) return;
      await userEvent.click(button);
      expect(
        await screen.findByText(/the summary shows the node's notes/),
      ).toBeInTheDocument();
    },
  );

  // Without manage:rolling_update the credentials are never read, so the
  // panel cannot say they are missing, even where they are stored.
  it("hides the action, and what it needs, from a user who cannot manage rolling updates", async () => {
    granted = new Set();
    serveReady();
    renderPanel();

    expect(await screen.findByText("pve-manager")).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /Update this node/ }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText(/needs SSH credentials/)).not.toBeInTheDocument();
  });
});
