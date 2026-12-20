import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import { clearTokens } from "@/lib/api-client";
import { queryClient } from "@/lib/query-client";
import {
  ADMIN,
  authResponse,
  callerOf,
  deferred,
  flush,
  installFakeServer,
  json,
  VIEWER,
  type FakeServer,
} from "@/test/fake-server";
import { emptyPerSessionStores } from "@/test/per-session-stores";
import type { User } from "@/types/api";
import { useAuthStore } from "@/stores/auth-store";
import type { ResourceKind } from "../types/vm";
import { MigrateJobDialog } from "./MigrateJobDialog";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

/**
 * Creating a migration job and running its pre-flight check are two requests,
 * the second sent when the first has been answered. The check is a write to the
 * job the create just made — it sets it to "checking", records the report and
 * moves it on, to pending or to failed — and it needs manage:migration, not
 * ownership of the job. So once the user who pressed the button has signed out,
 * it must not go out for them: it would run as whoever signs in next.
 */

const CLUSTER = "cluster01";
const CREATE = "POST /api/v1/migrations";
const CHECK = "POST /api/v1/migrations/job-01/check";

const NODES = ["pve-01", "pve-02"].map((name, i) => ({
  id: `node-0${String(i + 1)}`,
  cluster_id: CLUSTER,
  name,
  status: "online",
  pve_version: "pve-manager/9.3.1/0123abcd",
}));

let server: FakeServer;
let created: ReturnType<typeof deferred<Response>>;
/** Who sent each pre-flight check. */
let checkCallers: string[];

async function signInAs(user: User) {
  server.routes["POST /api/v1/auth/login"] = () => json(authResponse(user));
  await act(async () => {
    await useAuthStore
      .getState()
      .login({ email: user.email, password: "example-password" });
  });
}

async function sessionEnds() {
  await act(async () => {
    await useAuthStore.getState().logout();
  });
  await signInAs(VIEWER);
}

/** The dialog as VMDetailPage keeps it: mounted, open or closed. */
function dialog(status: string, open = true, kind: ResourceKind = "vm") {
  return (
    <QueryClientProvider client={queryClient}>
      <MigrateJobDialog
        open={open}
        onOpenChange={() => undefined}
        clusterId={CLUSTER}
        resourceId="guest-01"
        vmid={101}
        vmName="linux01"
        kind={kind}
        currentNode="pve-01"
        status={status}
      />
    </QueryClientProvider>
  );
}

async function pressCreate(status = "running") {
  const user = userEvent.setup();
  const view = render(dialog(status));
  const button = await screen.findByRole("button", {
    name: "Run pre-flight checks",
  });
  // Enabled once the nodes are read and a target is picked.
  await waitFor(() => {
    expect(button).toBeEnabled();
  });
  await user.click(button);
  await waitFor(() => {
    expect(server.times(CREATE)).toBe(1);
  });
  return view;
}

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  clearTokens();
  queryClient.clear();
  emptyPerSessionStores();
  useAuthStore.setState({
    user: null,
    permissions: [],
    isAuthenticated: false,
    isLoading: false,
    isInitialized: true,
    totpPending: false,
    totpPendingToken: null,
    isLoggingOut: false,
    signedOutByUser: false,
  });
  server = installFakeServer();
  server.routes["POST /api/v1/auth/logout"] = () =>
    new Response(null, { status: 204 });
  server.routes["POST /api/v1/auth/refresh"] = () => json({}, 401);
  created = deferred<Response>();
  checkCallers = [];
  server.routes["GET /api/v1/clusters"] = () => json({ items: [], total: 0 });
  server.routes[`GET /api/v1/clusters/${CLUSTER}/nodes`] = () =>
    json({ items: NODES, total: NODES.length });
  server.routes[CREATE] = () => created.promise;
  server.routes[CHECK] = (init) => {
    checkCallers.push(callerOf(init));
    return json({ passed: true, checks: [] });
  };
});

afterEach(() => {
  vi.unstubAllGlobals();
  clearTokens();
  queryClient.clear();
  localStorage.clear();
  emptyPerSessionStores();
});

describe("MigrateJobDialog, creating a job and checking it", () => {
  it("does not run the check on the job when the session that created it has ended", async () => {
    await signInAs(ADMIN);
    const view = await pressCreate();
    view.unmount(); // AppShell goes with the session; the second request does not

    await sessionEnds();
    created.resolve(json({ id: "job-01", status: "pending" })); // the create already out finishes
    await flush();
    await flush();

    expect(server.times(CHECK)).toBe(0);
    expect(checkCallers).toEqual([]);
  });

  it("control: runs the check, as the user who created the job, when the session goes on", async () => {
    await signInAs(ADMIN);
    await pressCreate();

    created.resolve(json({ id: "job-01", status: "pending" }));
    await waitFor(() => {
      expect(server.times(CHECK)).toBe(1);
    });

    expect(checkCallers).toEqual([ADMIN.id]);
  });
});

// The dialog stays mounted while closed: a check sent for a create that landed
// then is nobody's to show, so its failure is toasted, and not left behind for
// the reopened dialog.
it("toasts a pre-flight check that fails after the dialog was closed, once", async () => {
  server.routes[CHECK] = () =>
    json({ error: "bad_request", message: "Refused for a reason" }, 400);
  await signInAs(ADMIN);
  const view = await pressCreate();
  view.rerender(dialog("running", false));

  created.resolve(json({ id: "job-01", status: "pending" }));
  await waitFor(() => {
    expect(toast.error).toHaveBeenCalledWith(
      "Checking the migration of linux01 failed: Refused for a reason",
    );
  });
  await flush();
  expect(toast.error).toHaveBeenCalledTimes(1);

  view.rerender(dialog("running"));
  expect(screen.queryByText("Refused for a reason")).toBeNull();
});

// The app's toast reports a refused execute; the dialog's own promise must not
// reject unhandled beside it (vitest fails the file on one).
it("reports a refused execute once, through the app's toast", async () => {
  server.routes["GET /api/v1/migrations/job-01"] = () =>
    json({
      id: "job-01",
      status: "pending",
      check_results: { passed: true, checks: [] },
    });
  server.routes["POST /api/v1/migrations/job-01/execute"] = () =>
    json({ error: "bad_request", message: "Refused for a reason" }, 400);
  await signInAs(ADMIN);
  await pressCreate();
  created.resolve(json({ id: "job-01", status: "pending" }));

  await userEvent
    .setup()
    .click(await screen.findByRole("button", { name: "Execute migration" }));

  await waitFor(() => {
    expect(toast.error).toHaveBeenCalledWith("Refused for a reason");
  });
  await flush();
  expect(toast.error).toHaveBeenCalledTimes(1);
});

describe("MigrateJobDialog, a stopped HA guest", () => {
  // While HA is disarmed in ignore mode Proxmox migrates it directly.
  it.each([
    [
      "warns that the HA manager moves it, and executes only 'anyway'",
      { "armed-state": "armed" },
      "Execute migration anyway",
    ],
    [
      "warns of nothing while HA is disarmed in ignore mode",
      { "armed-state": "disarmed", resource_mode: "ignore" },
      "Execute migration",
    ],
  ])("%s", async (_name, fencing, execute) => {
    server.routes[`GET /api/v1/clusters/${CLUSTER}/vms`] = () =>
      json({
        items: [{ id: "guest-01", vmid: 101, ha_state: "stopped" }],
        total: 1,
      });
    server.routes[`GET /api/v1/clusters/${CLUSTER}/ha/status`] = () =>
      json({
        items: [{ id: "fencing", type: "fencing", status: "", ...fencing }],
        total: 1,
      });
    server.routes["GET /api/v1/migrations/job-01"] = () =>
      json({
        id: "job-01",
        status: "pending",
        check_results: { passed: true, checks: [] },
      });
    await signInAs(ADMIN);
    await pressCreate("stopped");

    created.resolve(json({ id: "job-01", status: "pending" }));
    expect(await screen.findByRole("button", { name: execute })).toBeEnabled();
    expect(
      screen.queryByText("This guest is stopped and HA-managed") !== null,
    ).toBe(execute.endsWith("anyway"));
  });
});

// The dialog stays mounted, closed, on every guest page: HA's status, which
// the server reads from Proxmox, is asked for only while it is open.
it("asks for HA's status only while open", async () => {
  const vms = `GET /api/v1/clusters/${CLUSTER}/vms`;
  const status = `GET /api/v1/clusters/${CLUSTER}/ha/status`;
  server.routes[vms] = () =>
    json({
      items: [{ id: "guest-01", vmid: 101, ha_state: "stopped" }],
      total: 1,
    });
  server.routes[status] = () => json({ items: [], total: 0 });
  await signInAs(ADMIN);
  const view = render(dialog("stopped", false));
  await waitFor(() => {
    expect(server.times(vms)).toBeGreaterThan(0);
  });
  await flush();
  expect(server.times(status)).toBe(0);

  view.rerender(dialog("stopped", true));
  await waitFor(() => {
    expect(server.times(status)).toBe(1);
  });
});

describe("MigrateJobDialog, a running VM with local disks", () => {
  // Proxmox's preconditions say a live move copies its local disks: the dialog
  // offers the target node's image stores, as Proxmox's Migrate window does,
  // and sends the one chosen; "Current layout" sends none.
  it("offers the target node's image stores and sends the one chosen", async () => {
    let sent: Record<string, unknown> = {};
    server.routes[`GET /api/v1/clusters/${CLUSTER}/vms/guest-01/migrate`] =
      () =>
        json({
          running: true,
          local_disks: [
            { volid: "store01:vm-101-disk-0", cdrom: false, unused: false },
          ],
          moves_local_disks: true,
        });
    const store = (node_id: string, storage: string, content: string) => ({
      node_id,
      storage,
      type: "lvmthin",
      content,
      active: true,
      enabled: true,
      shared: false,
    });
    server.routes[`GET /api/v1/clusters/${CLUSTER}/storage`] = () =>
      json({
        items: [
          store("node-02", "store02", "images,rootdir"),
          store("node-02", "store03", "iso"),
          store("node-01", "store04", "images"),
        ],
        total: 3,
      });
    server.routes[CREATE] = (init) => {
      const body = init?.body;
      sent = (typeof body === "string" ? JSON.parse(body) : {}) as Record<
        string,
        unknown
      >;
      return created.promise;
    };
    await signInAs(ADMIN);
    const user = userEvent.setup();
    render(dialog("running"));

    await user.click(
      await screen.findByRole("combobox", { name: "Target storage" }),
    );
    expect(
      screen.queryByRole("option", { name: /store03|store04/ }),
    ).toBeNull();
    await user.click(await screen.findByRole("option", { name: /store02/ }));
    await user.click(
      screen.getByRole("button", { name: "Run pre-flight checks" }),
    );

    await waitFor(() => {
      expect(sent).toMatchObject({
        migration_mode: "live",
        target_node: "pve-02",
        target_storage: "store02",
      });
    });
  });
});

describe("MigrateJobDialog, local disks of a suspended state", () => {
  // Proxmox's Migrate window adds vm-state to the content a target store needs
  // when a local volume holds the VM's state: a vm-vol-only store is not offered.
  it("offers only stores that take vm-state content", async () => {
    server.routes[`GET /api/v1/clusters/${CLUSTER}/vms/guest-01/migrate`] =
      () =>
        json({
          running: true,
          local_disks: [
            {
              volid: "store01:vm-101-state-s1",
              cdrom: false,
              unused: false,
              vmstate: true,
            },
          ],
          moves_local_disks: true,
        });
    const store = (storage: string, content: string) => ({
      node_id: "node-02",
      storage,
      type: "lvmthin",
      content,
      active: true,
      enabled: true,
      shared: false,
    });
    server.routes[`GET /api/v1/clusters/${CLUSTER}/storage`] = () =>
      json({
        items: [store("store02", "images"), store("store03", "vm-vol")],
        total: 2,
      });
    await signInAs(ADMIN);
    const user = userEvent.setup();
    render(dialog("running"));

    await user.click(
      await screen.findByRole("combobox", { name: "Target storage" }),
    );

    expect(
      await screen.findByRole("option", { name: /store02/ }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: /store03/ })).toBeNull();
  });
});

describe("MigrateJobDialog, a node Proxmox refuses", () => {
  // Proxmox's preconditions say why it refuses a node: the node is offered
  // disabled with that reason, and an allowed one is picked instead.
  it("shows the refused node disabled with Proxmox's reason", async () => {
    const nodes = ["pve-01", "pve-02", "pve-03"].map((name, i) => ({
      id: `node-0${String(i + 1)}`,
      cluster_id: CLUSTER,
      name,
      status: "online",
    }));
    server.routes[`GET /api/v1/clusters/${CLUSTER}/nodes`] = () =>
      json({ items: nodes, total: nodes.length });
    server.routes[`GET /api/v1/clusters/${CLUSTER}/vms/guest-01/migrate`] =
      () =>
        json({
          running: true,
          local_disks: [],
          moves_local_disks: false,
          not_allowed_nodes: {
            "pve-02": {
              guest_identity_unsupported: {
                version: "9.2.32",
                required_version: "9.2.33",
              },
            },
            "pve-03": {},
          },
        });
    await signInAs(ADMIN);
    const user = userEvent.setup();
    render(dialog("running"));

    const trigger = await screen.findByRole("combobox", {
      name: "Target node",
    });
    await waitFor(() => {
      expect(trigger).toHaveTextContent("pve-03");
    });
    await user.click(trigger);
    const refused = await screen.findByRole("option", { name: /pve-02/ });
    expect(refused).toHaveAttribute("aria-disabled", "true");
    expect(refused).toHaveTextContent(
      "runs Proxmox VE 9.2.32; this guest needs 9.2.33 or later",
    );
  });
});

describe("MigrateJobDialog, to another cluster", () => {
  // From a source on 9.2.33 or later, Options offer Proxmox's allow-new-uid,
  // off by default; switched on, the start of the job asks for it.
  it("starts the job with allow_new_uid when the option is on", async () => {
    let started: unknown;
    server.routes["GET /api/v1/clusters"] = () =>
      json({
        items: [
          { id: CLUSTER, name: "cluster01" },
          { id: "cluster02", name: "cluster02" },
        ],
        total: 2,
      });
    server.routes[`GET /api/v1/clusters/${CLUSTER}/nodes`] = () =>
      json({
        items: NODES.map((n) => ({
          ...n,
          pve_version: "pve-manager/9.3.1/0123abcd",
        })),
        total: NODES.length,
      });
    server.routes["GET /api/v1/clusters/cluster02/nodes"] = () =>
      json({
        items: [
          {
            id: "node-11",
            cluster_id: "cluster02",
            name: "pve-03",
            status: "online",
          },
        ],
        total: 1,
      });
    server.routes["GET /api/v1/migrations/job-01"] = () =>
      json({
        id: "job-01",
        status: "pending",
        migration_mode: "live",
        upid: "",
        progress: 0,
        error_message: "",
        target_storage: "",
        check_results: { passed: true, checks: [] },
      });
    // Held, so the dialog stays on its checks: the request is what is asserted.
    server.routes["POST /api/v1/migrations/job-01/execute"] = (init) => {
      started =
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      return deferred<Response>().promise;
    };
    await signInAs(ADMIN);
    const user = userEvent.setup();
    render(dialog("running"));

    await user.click(
      await screen.findByRole("combobox", { name: "Migration type" }),
    );
    await user.click(
      await screen.findByRole("option", { name: "To another cluster" }),
    );
    await user.click(screen.getByRole("combobox", { name: "Target cluster" }));
    await user.click(await screen.findByRole("option", { name: "cluster02" }));
    const option = screen.getByRole("switch", {
      name: "Give the guest a new identity if the target cluster already has it",
    });
    expect(option).not.toBeChecked();
    await user.click(option);
    const create = screen.getByRole("button", {
      name: "Run pre-flight checks",
    });
    await waitFor(() => {
      expect(create).toBeEnabled();
    });
    await user.click(create);
    created.resolve(json({ id: "job-01", status: "pending" }));
    await user.click(
      await screen.findByRole("button", { name: "Execute migration" }),
    );

    await waitFor(() => {
      expect(started).toEqual({ allow_new_uid: true });
    });
  });
});

describe("MigrateJobDialog, a container", () => {
  // Proxmox's Migrate window shows a container's Mode, not a live switch: a
  // running one moves in restart mode (restart=1), a stopped one offline.
  it.each([
    ["running", "Restart mode", true],
    ["stopped", "Offline", false],
  ])(
    "shows a %s container's mode and sends it",
    async (status, mode, online) => {
      let sent: Record<string, unknown> = {};
      server.routes[CREATE] = (init) => {
        sent = (
          typeof init?.body === "string" ? JSON.parse(init.body) : {}
        ) as Record<string, unknown>;
        return created.promise;
      };
      await signInAs(ADMIN);
      const user = userEvent.setup();
      render(dialog(status, true, "ct"));

      expect(await screen.findByText(mode)).toBeInTheDocument();
      expect(
        screen.queryByRole("switch", { name: "Live migration" }),
      ).toBeNull();
      const button = screen.getByRole("button", {
        name: "Run pre-flight checks",
      });
      await waitFor(() => {
        expect(button).toBeEnabled();
      });
      await user.click(button);
      await waitFor(() => {
        expect(sent).toMatchObject({ vm_type: "lxc", online });
      });
    },
  );

  // Proxmox moves no volume of a running container on its node.
  it("offers a running container no move of its disks on its node", async () => {
    await signInAs(ADMIN);
    const user = userEvent.setup();
    render(dialog("running", true, "ct"));

    await user.click(
      await screen.findByRole("combobox", { name: "What to move" }),
    );
    const storage = await screen.findByRole("option", {
      name: /Its disks, to another storage/,
    });
    expect(storage).toHaveAttribute("aria-disabled", "true");
    expect(storage).toHaveTextContent("not while the container runs");
  });
});

describe("MigrateJobDialog, the job's options", () => {
  // A running VM's conntrack state goes along only when both nodes report it;
  // a running container's shutdown timeout and a skipped config check ride too.
  it.each([
    [
      "vm",
      "vms",
      true,
      { with_conntrack_state: true, skip_config_check: true },
    ],
    [
      "vm",
      "vms",
      false,
      { with_conntrack_state: false, skip_config_check: true },
    ],
    [
      "ct",
      "containers",
      true,
      { restart_timeout: 60, skip_config_check: true },
    ],
  ] as const)(
    "sends a %s's options",
    async (kind, path, targetSupports, want) => {
      let sent: Record<string, unknown> = {};
      server.routes[
        `GET /api/v1/clusters/${CLUSTER}/${path}/guest-01/migrate`
      ] = () =>
        json({
          running: true,
          has_dbus_vmstate: true,
          local_disks: [],
          moves_local_disks: false,
        });
      server.routes[
        `GET /api/v1/clusters/${CLUSTER}/nodes/pve-02/migration-capabilities`
      ] = () => json({ has_dbus_vmstate: targetSupports });
      server.routes[CREATE] = (init) => {
        sent = (
          typeof init?.body === "string" ? JSON.parse(init.body) : {}
        ) as Record<string, unknown>;
        return created.promise;
      };
      await signInAs(ADMIN);
      const user = userEvent.setup();
      render(dialog("running", true, kind));

      if (kind === "ct") {
        await user.type(
          await screen.findByLabelText("Shutdown timeout (s)"),
          "60",
        );
      } else if (!targetSupports) {
        // Proxmox ticks it; the target cannot, so it is not sent.
        await screen.findByLabelText("Conntrack state");
      }
      await user.click(await screen.findByLabelText("Skip config check"));
      const button = screen.getByRole("button", {
        name: "Run pre-flight checks",
      });
      await waitFor(() => {
        expect(button).toBeEnabled();
      });
      await user.click(button);
      await waitFor(() => {
        expect(sent).toMatchObject(want);
      });
    },
  );

  // Only the source node reads skip-config-check; a failed capabilities read
  // counts as "target lacks support", as in Proxmox's window.
  it("offers skip config check by the source's version and warns when the target's capabilities fail", async () => {
    server.routes[`GET /api/v1/clusters/${CLUSTER}/vms/guest-01/migrate`] =
      () => json({ running: true, has_dbus_vmstate: true, local_disks: [] });
    server.routes[
      `GET /api/v1/clusters/${CLUSTER}/nodes/pve-02/migration-capabilities`
    ] = () => json({ error: "forbidden", message: "no" }, 403);
    server.routes[`GET /api/v1/clusters/${CLUSTER}/nodes`] = () =>
      json({
        items: NODES.map((n) => ({
          ...n,
          pve_version:
            n.name === "pve-01" ? "pve-manager/9.2.30/0123abcd" : n.pve_version,
        })),
        total: 2,
      });
    await signInAs(ADMIN);
    render(dialog("running"));

    expect(
      await screen.findByText(/Cannot migrate conntrack state, target node/),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("Skip config check")).toBeNull();
  });
});
