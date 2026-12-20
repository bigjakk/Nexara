import { afterEach, beforeEach, describe, it, expect, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { GUEST_ACTION_PERMISSIONS, grantPermissions } from "@/test/permissions";
import { VMActions } from "./VMActions";

const defaultProps = {
  clusterId: "c1",
  resourceId: "vm-1",
  kind: "vm" as const,
  status: "running",
  name: "test-vm",
  onClone: vi.fn(),
  onMigrate: vi.fn(),
  onDestroy: vi.fn(),
};

const menuItems = () =>
  screen.getAllByRole("menuitem").map((item) => item.textContent);

describe("VMActions", () => {
  beforeEach(() => {
    grantPermissions(...GUEST_ACTION_PERMISSIONS);
  });
  afterEach(() => {
    vi.restoreAllMocks();
  });

  // A failed power task unmounted its banner at once and wrote the status the
  // action wanted: the header read Running while the VM was still off.
  it("keeps a failed task's banner and leaves the guest's state alone", async () => {
    const upid = "UPID:pve-01:00000001:00000002:00000003:qmstart:101:x:";
    vi.spyOn(apiClient, "post").mockResolvedValue({ upid, status: "OK" });
    vi.spyOn(apiClient, "get").mockResolvedValue({
      upid,
      status: "stopped",
      exit_status: "start failed: QEMU exited with code 1",
    });
    const client = createTestQueryClient({ keepCache: true });
    const key = ["clusters", "c1", "vms", "vm-1"];
    client.setQueryData(key, { status: "stopped" });
    renderWithProviders(<VMActions {...defaultProps} status="stopped" />, {
      client,
    });
    await userEvent
      .setup()
      .click(screen.getByRole("button", { name: "Start" }));

    expect(
      await screen.findByText(
        "Task failed: start failed: QEMU exited with code 1",
      ),
    ).toBeInTheDocument();
    expect(client.getQueryData(key)).toEqual({ status: "stopped" });
  });

  // Every action was offered whatever the role, and the server refused it.
  it("offers a user without the permissions no action", () => {
    grantPermissions("view:vm");
    renderWithProviders(<VMActions {...defaultProps} onSnapshot={vi.fn()} />);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it.each([
    {
      name: "a running VM leads with Shutdown",
      props: { status: "running" },
      button: "Shutdown",
      others: ["Reboot", "Stop", "Reset", "Suspend", "Hibernate"],
    },
    {
      name: "a running container has no Reset",
      props: { status: "running", kind: "ct" as const },
      button: "Shutdown",
      others: ["Reboot", "Stop", "Suspend"],
    },
    {
      // Proxmox refuses Start for a VM whose process runs.
      name: "a paused VM leads with Resume, not a Start Proxmox refuses",
      props: { status: "suspended" },
      button: "Resume",
      others: ["Stop", "Reset"],
    },
    {
      name: "a VM asleep in S3 leads with Resume, without Shutdown",
      props: { status: "running", runState: "suspended" },
      button: "Resume",
      others: ["Stop", "Reset"],
    },
  ])(
    "$name and folds the rest beside it",
    async ({ props, button, others }) => {
      renderWithProviders(<VMActions {...defaultProps} {...props} />);
      expect(screen.getByRole("button", { name: button })).toBeEnabled();

      await userEvent.click(
        screen.getByRole("button", { name: "More power actions" }),
      );
      expect(menuItems()).toEqual(others);
    },
  );

  // Shutdown is Proxmox's noun on the button; the question needs the verb.
  it.each([
    { action: "Stop", inMenu: true, title: "Stop test-vm?" },
    { action: "Shutdown", inMenu: false, title: "Shut down test-vm?" },
    { action: "Hibernate", inMenu: true, title: "Hibernate test-vm?" },
  ])(
    "asks before $action, naming the guest",
    async ({ action, inMenu, title }) => {
      renderWithProviders(<VMActions {...defaultProps} />);
      if (inMenu) {
        await userEvent.click(
          screen.getByRole("button", { name: "More power actions" }),
        );
        await userEvent.click(screen.getByRole("menuitem", { name: action }));
      } else {
        await userEvent.click(screen.getByRole("button", { name: action }));
      }
      expect(
        await screen.findByRole("dialog", { name: title }),
      ).toBeInTheDocument();
    },
  );

  it("offers a stopped guest Start alone", () => {
    renderWithProviders(<VMActions {...defaultProps} status="stopped" />);
    expect(screen.getByRole("button", { name: "Start" })).toBeEnabled();
    expect(
      screen.queryByRole("button", { name: "More power actions" }),
    ).toBeNull();
  });

  // A hibernated VM's lock refuses snapshots, clones and migrations, and its
  // start resumes it, as Proxmox's own Resume does.
  it("offers a hibernated VM Resume and nothing its lock refuses", async () => {
    renderWithProviders(
      <VMActions
        {...defaultProps}
        status="stopped"
        lockState="suspended"
        onSnapshot={vi.fn()}
      />,
    );
    expect(screen.getByRole("button", { name: "Resume" })).toBeEnabled();
    for (const name of ["Start", "Snapshot", "Migrate"]) {
      expect(screen.queryByRole("button", { name })).toBeNull();
    }
    await userEvent.click(screen.getByRole("button", { name: "More actions" }));
    expect(screen.queryByRole("menuitem", { name: "Clone" })).toBeNull();
  });

  it("keeps Snapshot and Migrate one click away, and Snapshot off a template", () => {
    const { unmount } = renderWithProviders(
      <VMActions {...defaultProps} onSnapshot={vi.fn()} />,
    );
    expect(screen.getByRole("button", { name: "Snapshot" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Migrate" })).toBeEnabled();
    unmount();

    renderWithProviders(
      <VMActions {...defaultProps} template onSnapshot={vi.fn()} />,
    );
    expect(screen.queryByRole("button", { name: "Snapshot" })).toBeNull();
  });

  it.each([
    { status: "running", destroyDisabled: "true" },
    { status: "stopped", destroyDisabled: null },
  ])(
    "puts Clone and Destroy under More, Destroy unavailable while running ($status)",
    async ({ status, destroyDisabled }) => {
      const onClone = vi.fn();
      renderWithProviders(
        <VMActions {...defaultProps} status={status} onClone={onClone} />,
      );
      await userEvent.click(
        screen.getByRole("button", { name: "More actions" }),
      );

      expect(
        screen
          .getByRole("menuitem", { name: "Destroy" })
          .getAttribute("aria-disabled"),
      ).toBe(destroyDisabled);
      await userEvent.click(screen.getByRole("menuitem", { name: "Clone" }));
      expect(onClone).toHaveBeenCalledOnce();
    },
  );

  // A hung shutdown held the guest: every power action stayed disabled while
  // it ran, so it could not be stopped. Stop now stays, and overrules it, on a
  // VM and on a container alike.
  it.each([
    ["vm", "vms", "qmshutdown"],
    ["ct", "containers", "vzshutdown"],
  ] as const)(
    "offers Stop during its own shutdown, overruling it (%s)",
    async (kind, route, task) => {
      const post = vi
        .spyOn(apiClient, "post")
        .mockResolvedValue({ upid: `UPID:pve-01:1:2:3:${task}:101:x:` });
      vi.spyOn(apiClient, "get").mockImplementation((path) =>
        Promise.resolve(
          String(path).endsWith(`/${route}/vm-1`)
            ? { id: "vm-1", vmid: 101, node_id: "n1", ha_state: "" }
            : { status: "running", exit_status: "" },
        ),
      );
      vi.spyOn(apiClient, "list").mockResolvedValue([
        { id: "n1", name: "pve-01", pve_version: "pve-manager/8.2.0/abc" },
      ]);
      vi.spyOn(apiClient, "page").mockResolvedValue({ items: [], total: 0 });
      const user = userEvent.setup();
      renderWithProviders(<VMActions {...defaultProps} kind={kind} />);

      await user.click(screen.getByRole("button", { name: "Shutdown" }));
      const shutdown = await screen.findByRole("dialog");
      await user.click(
        within(shutdown).getByRole("button", { name: "Shut down" }),
      );
      await screen.findByRole("status");
      await user.click(
        screen.getByRole("button", { name: "More power actions" }),
      );
      expect(screen.getByRole("menuitem", { name: "Reboot" })).toHaveAttribute(
        "aria-disabled",
        "true",
      );
      // jsdom ignores pointer-events, so a disabled item would still take the click.
      expect(
        screen.getByRole("menuitem", { name: "Stop" }),
      ).not.toHaveAttribute("aria-disabled", "true");
      await user.click(screen.getByRole("menuitem", { name: "Stop" }));

      const stop = await screen.findByRole("dialog", {
        name: "Stop test-vm?",
      });
      expect(
        within(stop).getByRole("checkbox", {
          name: "Overrule active shutdown tasks",
        }),
      ).toBeChecked();
      await user.click(within(stop).getByRole("button", { name: "Stop" }));
      await waitFor(() => {
        expect(post).toHaveBeenLastCalledWith(
          `/api/v1/clusters/c1/${route}/vm-1/status`,
          { action: "stop", overrule_shutdown: true },
        );
      });
    },
  );
});
