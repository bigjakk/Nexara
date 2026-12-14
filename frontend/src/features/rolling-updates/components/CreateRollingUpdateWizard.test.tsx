import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { CreateRollingUpdateWizard } from "./CreateRollingUpdateWizard";
import { ApiClientError } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";

const CLUSTER = "cccccccc-0000-0000-0000-000000000001";
const PREFLIGHT_PATH = `/api/v1/clusters/${CLUSTER}/rolling-updates/preflight-ha`;
const CREATE_PATH = `/api/v1/clusters/${CLUSTER}/rolling-updates`;
const SSH_PATH = `/api/v1/clusters/${CLUSTER}/ssh-credentials/configured`;

const getMock = vi.fn();
const postMock = vi.fn();

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock({
    list: (path: string) =>
      Promise.resolve(
        path === `/api/v1/clusters/${CLUSTER}/nodes`
          ? [
              { id: "n1", name: "pve-01", status: "online" },
              { id: "n2", name: "pve-02", status: "online" },
            ]
          : [],
      ),
    get: (path: string) => getMock(path) as unknown,
    post: (path: string, body: unknown) => postMock(path, body) as unknown,
  }),
);

beforeEach(() => {
  getMock.mockReset();
  getMock.mockResolvedValue(null);
  postMock.mockReset();
  postMock.mockResolvedValue({ conflicts: [], has_errors: false });
});

async function openWithBothNodes(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "New rolling update" }));
  await user.click(await screen.findByRole("button", { name: "Select all" }));
}

describe("CreateRollingUpdateWizard", () => {
  // A pre-flight error under "warn" leads the review and needs an explicit
  // tick before Next.
  it("holds Next on a pre-flight error until Start anyway is ticked", async () => {
    postMock.mockResolvedValue({
      has_errors: true,
      conflicts: [
        {
          source: "ha_rule",
          type: "pin",
          severity: "warning",
          message: "a warning",
          node: "pve-01",
        },
        {
          source: "capacity",
          type: "insufficient_memory",
          severity: "error",
          message: "Insufficient memory",
          node: "pve-02",
        },
      ],
    });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<CreateRollingUpdateWizard clusterId={CLUSTER} />);
    await openWithBothNodes(user);
    await user.click(screen.getByRole("button", { name: "Next" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "1 problem will make this job fail",
    );
    const messages = screen.getAllByText(/^(a warning|Insufficient memory)$/);
    expect(messages.map((m) => m.textContent)).toEqual([
      "Insufficient memory",
      "a warning",
    ]);
    const next = screen.getByRole("button", { name: "Next" });
    expect(next).toBeDisabled();

    await user.click(screen.getByLabelText(/Start anyway/));
    expect(next).toBeEnabled();
  });

  // The pre-flight's capacity check depends on how many nodes are drained at
  // once, so Parallelism is set before it runs, not on the step after it.
  it("runs the pre-flight with the parallelism the job will use", async () => {
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<CreateRollingUpdateWizard clusterId={CLUSTER} />);
    await openWithBothNodes(user);

    fireEvent.change(screen.getByLabelText(/Parallelism/), {
      target: { value: "2" },
    });
    await user.click(screen.getByRole("button", { name: "Next" }));

    await waitFor(() => {
      expect(postMock).toHaveBeenCalledWith(PREFLIGHT_PATH, {
        nodes: ["pve-01", "pve-02"],
        parallelism: 2,
        with_local_disks: true,
      });
    });
  });

  // Allow local disk migration is set before the pre-flight, which names the
  // VMs whose migration fails without it, and the job is created with it.
  it("sends Allow local disk migration to the pre-flight and the create", async () => {
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<CreateRollingUpdateWizard clusterId={CLUSTER} />);
    await openWithBothNodes(user);
    const allow = screen.getByRole("switch", {
      name: "Allow local disk migration",
    });
    expect(allow).toBeChecked();
    await user.click(allow);
    await user.click(screen.getByRole("button", { name: "Next" }));
    await user.click(await screen.findByRole("button", { name: "Next" }));
    await user.click(screen.getByRole("switch", { name: "Start immediately" }));
    await user.click(screen.getByRole("button", { name: "Create job" }));

    await waitFor(() => {
      for (const path of [PREFLIGHT_PATH, CREATE_PATH]) {
        expect(postMock).toHaveBeenCalledWith(
          path,
          expect.objectContaining({ with_local_disks: false }),
        );
      }
    });
  });

  it("still has Reboot after update off when reopened after a close", async () => {
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<CreateRollingUpdateWizard clusterId={CLUSTER} />);
    await openWithBothNodes(user);
    await user.keyboard("{Escape}");

    await openWithBothNodes(user);
    await user.click(screen.getByRole("button", { name: "Next" }));
    await user.click(await screen.findByRole("button", { name: "Next" }));

    expect(
      await screen.findByRole("switch", { name: "Reboot after update" }),
    ).not.toBeChecked();
  });

  // "Create and start" starts the job without the Start confirmation, so its
  // last step says what Start does, in the confirmation's own words.
  it("says what the job does on the last step while Start immediately is on", async () => {
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<CreateRollingUpdateWizard clusterId={CLUSTER} />);
    await openWithBothNodes(user);
    await user.click(screen.getByRole("button", { name: "Next" }));
    await user.click(await screen.findByRole("button", { name: "Next" }));

    const steps = await screen.findByText(/Each node is drained/);
    expect(steps).toHaveTextContent("Nexara updates one node at a time");
    await user.click(screen.getByRole("switch", { name: "Start immediately" }));
    expect(screen.queryByText(/Each node is drained/)).not.toBeInTheDocument();
  });

  // The automated upgrade is on by default, but the create is refused for a
  // cluster with no SSH credential. One the caller may not read (an Operator)
  // is unknown rather than absent, so it stays on and the create decides.
  it.each([
    {
      ssh: "configured",
      read: () => Promise.resolve({ configured: true }),
      automated: true,
    },
    {
      ssh: "not configured",
      read: () => Promise.resolve({ configured: false }),
      automated: false,
    },
    {
      ssh: "unreadable",
      read: () =>
        Promise.reject(
          new ApiClientError(403, { error: "forbidden", message: "" }),
        ),
      automated: true,
    },
  ])(
    "creates the job with auto_upgrade $automated when SSH is $ssh",
    async ({ read, automated }) => {
      getMock.mockImplementation((path: string) =>
        path === SSH_PATH ? read() : Promise.resolve(null),
      );
      const user = userEvent.setup({ delay: null });
      renderWithProviders(<CreateRollingUpdateWizard clusterId={CLUSTER} />);
      await openWithBothNodes(user);
      await user.click(screen.getByRole("button", { name: "Next" }));
      await user.click(await screen.findByRole("button", { name: "Next" }));

      const toggle = await screen.findByRole("switch", {
        name: "Automated upgrade (SSH)",
      });
      await waitFor(() => {
        expect(toggle).toHaveAttribute("aria-checked", String(automated));
      });
      // Usable exactly when it defaults on: a refused Operator must turn it off.
      expect(toggle).toHaveProperty("disabled", !automated);
      await user.click(
        screen.getByRole("switch", { name: "Start immediately" }),
      );
      await user.click(screen.getByRole("button", { name: "Create job" }));

      await waitFor(() => {
        expect(postMock).toHaveBeenCalledWith(
          CREATE_PATH,
          expect.objectContaining({ auto_upgrade: automated }),
        );
      });
    },
  );

  // The Ceph options are offered only when the pre-flight says the cluster
  // runs Ceph, and what they are set to is what the create sends.
  it.each([
    { cluster: "a Ceph cluster", ceph: { status: "clean" }, offered: true },
    {
      cluster: "a cluster without Ceph",
      ceph: { status: "absent" },
      offered: false,
    },
  ])(
    "offers the Ceph options on $cluster: $offered",
    async ({ ceph, offered }) => {
      postMock.mockImplementation((path: string) =>
        Promise.resolve(
          path === PREFLIGHT_PATH
            ? {
                conflicts: [],
                has_errors: false,
                ceph: {
                  ...ceph,
                  pgs_not_clean: 0,
                  pgs_total: 128,
                  osds_up: 3,
                  osds_total: 3,
                },
              }
            : { id: "j1" },
        ),
      );
      const user = userEvent.setup({ delay: null });
      renderWithProviders(<CreateRollingUpdateWizard clusterId={CLUSTER} />);
      await openWithBothNodes(user);
      await user.click(screen.getByRole("button", { name: "Next" }));
      await user.click(await screen.findByRole("button", { name: "Next" }));

      await screen.findByRole("switch", { name: "Reboot after update" });
      const noout = screen.queryByRole("switch", { name: "Hold noout" });
      expect(noout !== null).toBe(offered);
      expect(
        screen.queryByRole("switch", { name: "Wait for Ceph" }) !== null,
      ).toBe(offered);
      if (noout) await user.click(noout);
      await user.click(
        screen.getByRole("switch", { name: "Start immediately" }),
      );
      await user.click(screen.getByRole("button", { name: "Create job" }));

      await waitFor(() => {
        expect(postMock).toHaveBeenCalledWith(
          CREATE_PATH,
          expect.objectContaining({ ceph_wait: true, ceph_noout: !offered }),
        );
      });
    },
  );
});
