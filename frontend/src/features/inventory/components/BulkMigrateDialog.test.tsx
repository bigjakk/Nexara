import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClientProvider } from "@tanstack/react-query";
import type { Row } from "@tanstack/react-table";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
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
import type { InventoryRow } from "../types/inventory";
import { BulkMigrateDialog } from "./BulkMigrateDialog";

/**
 * For each selected guest the dialog creates a migration job and, when the
 * create is answered, runs its pre-flight check. The check is a write to the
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
  pve_version: "", // as the API sends a node it has not read yet
}));

const ROWS = [
  {
    original: {
      clusterId: CLUSTER,
      nodeName: "pve-01",
      name: "linux01",
      vmid: 101,
      type: "vm",
      status: "running",
      haState: "",
    },
  },
] as unknown as Row<InventoryRow>[];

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

async function pressCreate(rows = ROWS) {
  const user = userEvent.setup();
  const view = render(
    <QueryClientProvider client={queryClient}>
      <BulkMigrateDialog
        open
        onOpenChange={() => undefined}
        rows={rows}
        onComplete={() => undefined}
      />
    </QueryClientProvider>,
  );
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

describe("BulkMigrateDialog, creating jobs and checking them", () => {
  it("does not run the check on a job when the session that created it has ended", async () => {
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

describe("BulkMigrateDialog, a stopped HA guest", () => {
  // While HA is disarmed in ignore mode Proxmox migrates each directly.
  it.each([
    [
      "warns that the HA manager moves it, and executes only 'anyway'",
      { "armed-state": "armed" },
      "Execute 1 migration anyway",
    ],
    [
      "warns of nothing while HA is disarmed in ignore mode",
      { "armed-state": "disarmed", resource_mode: "ignore" },
      "Execute 1 migration",
    ],
  ])("%s", async (_name, fencing, execute) => {
    const [row] = ROWS;
    const stopped = [
      { original: { ...row?.original, status: "stopped", haState: "stopped" } },
    ] as unknown as Row<InventoryRow>[];
    server.routes[`GET /api/v1/clusters/${CLUSTER}/ha/status`] = () =>
      json({
        items: [{ id: "fencing", type: "fencing", status: "", ...fencing }],
        total: 1,
      });
    await signInAs(ADMIN);
    await pressCreate(stopped);

    created.resolve(json({ id: "job-01", status: "pending" }));
    expect(await screen.findByRole("button", { name: execute })).toBeEnabled();
    expect(
      screen.queryByText("1 selected guest is stopped and HA-managed") !== null,
    ).toBe(execute.endsWith("anyway"));
  });
});

describe("BulkMigrateDialog, a partly upgraded cluster", () => {
  // As in Proxmox's bulk migrate, a node older than 9.2.33 is refused for a
  // selection with a guest on a node at 9.2.33 or later: offered disabled, with
  // why, and not picked.
  it("disables a target older than the selection's source needs", async () => {
    // The older node first, where the least-loaded pick would land on it.
    const nodes = [
      ["pve-02", "pve-manager/9.2.32/0123abcd"],
      ["pve-01", "pve-manager/9.3.1/0123abcd"],
    ].map(([name, pve_version], i) => ({
      id: `node-0${String(i + 1)}`,
      cluster_id: CLUSTER,
      name,
      status: "online",
      pve_version,
    }));
    server.routes[`GET /api/v1/clusters/${CLUSTER}/nodes`] = () =>
      json({ items: nodes, total: nodes.length });
    await signInAs(ADMIN);
    const user = userEvent.setup();
    render(
      <QueryClientProvider client={queryClient}>
        <BulkMigrateDialog
          open
          onOpenChange={() => undefined}
          rows={ROWS}
          onComplete={() => undefined}
        />
      </QueryClientProvider>,
    );

    // The target node's select is the one showing the node it picked.
    const picked = await waitFor(() => {
      const trigger = screen
        .getAllByRole("combobox")
        .find((c) => c.textContent.includes("pve-01"));
      expect(trigger).toBeDefined();
      return trigger as HTMLElement;
    });
    await user.click(picked);
    const refused = await screen.findByRole("option", { name: /pve-02/ });
    expect(refused).toHaveAttribute("aria-disabled", "true");
    expect(refused).toHaveTextContent(
      "runs Proxmox VE 9.2.32; guests on pve-01 need 9.2.33 or later",
    );
  });
});

describe("BulkMigrateDialog, containers", () => {
  // The live switch is the VMs': as Proxmox's Migrate window, a running
  // container moves in restart mode (restart=1), a stopped one offline.
  it("sends each container's running state and offers no live switch", async () => {
    const sent: Record<string, unknown>[] = [];
    server.routes[CREATE] = (init) => {
      sent.push(
        (typeof init?.body === "string" ? JSON.parse(init.body) : {}) as Record<
          string,
          unknown
        >,
      );
      return created.promise;
    };
    const container = (vmid: number, status: string) => ({
      original: {
        ...ROWS[0]?.original,
        key: `${CLUSTER}:ct:${String(vmid)}`,
        name: `linux${String(vmid)}`,
        vmid,
        type: "ct",
        status,
      },
    });
    const rows = [
      container(201, "running"),
      container(202, "stopped"),
    ] as unknown as Row<InventoryRow>[];
    await signInAs(ADMIN);
    const user = userEvent.setup();
    render(
      <QueryClientProvider client={queryClient}>
        <BulkMigrateDialog
          open
          onOpenChange={() => undefined}
          rows={rows}
          onComplete={() => undefined}
        />
      </QueryClientProvider>,
    );

    expect(screen.queryByText("Live migration")).toBeNull();
    expect(
      screen.getByText(
        "A running container is shut down, moved and started again on the target.",
      ),
    ).toBeVisible();
    const button = await screen.findByRole("button", {
      name: "Run pre-flight checks",
    });
    await waitFor(() => {
      expect(button).toBeEnabled();
    });
    await user.click(button);
    await waitFor(() => {
      expect(sent).toHaveLength(2);
    });
    expect(sent.map((s) => [s["vmid"], s["online"]])).toEqual([
      [201, true],
      [202, false],
    ]);
  });
});

describe("BulkMigrateDialog, to another cluster", () => {
  // From a source on 9.2.33 or later the dialog offers Proxmox's allow-new-uid,
  // off by default, as the guest's Migrate dialog does; on, each start asks for it.
  it("starts the jobs with allow_new_uid when the option is on", async () => {
    let started: unknown;
    server.routes["GET /api/v1/clusters"] = () =>
      json({
        items: [CLUSTER, "cluster02"].map((id) => ({ id, name: id })),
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
        items: [{ id: "node-11", name: "pve-03", status: "online" }],
        total: 1,
      });
    // Held, so the dialog stays on its checks: the request is what is asserted.
    server.routes["POST /api/v1/migrations/job-01/execute"] = (init) => {
      started =
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      return deferred<Response>().promise;
    };
    await signInAs(ADMIN);
    const user = userEvent.setup();
    render(
      <QueryClientProvider client={queryClient}>
        <BulkMigrateDialog
          open
          onOpenChange={() => undefined}
          rows={ROWS}
          onComplete={() => undefined}
        />
      </QueryClientProvider>,
    );
    // In order: the migration type, then the target cluster.
    await user.click(
      (await screen.findAllByRole("combobox"))[0] as HTMLElement,
    );
    await user.click(
      await screen.findByRole("option", { name: "To another cluster" }),
    );
    await user.click(
      (await screen.findAllByRole("combobox"))[1] as HTMLElement,
    );
    await user.click(await screen.findByRole("option", { name: "cluster02" }));
    const option = await screen.findByRole("switch", {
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
      await screen.findByRole("button", { name: "Execute 1 migration" }),
    );

    await waitFor(() => {
      expect(started).toEqual({ allow_new_uid: true });
    });
  });
});

describe("BulkMigrateDialog, a failed check", () => {
  // A guest that fails its checks says which and why, as the other dialogs do.
  it("names the check a guest failed and its reason", async () => {
    server.routes[CHECK] = () =>
      json({
        passed: false,
        checks: [
          { name: "target_node_online", severity: "pass", message: "Online" },
          {
            name: "ha_resource",
            severity: "fail",
            message: "The guest is an HA resource.",
          },
        ],
      });
    await signInAs(ADMIN);
    await pressCreate();

    created.resolve(json({ id: "job-01", status: "pending" }));

    expect(
      await screen.findByText("HA resource: The guest is an HA resource."),
    ).toBeInTheDocument();
  });
});

describe("BulkMigrateDialog, a handed over guest", () => {
  it("shows what happens to the customer's access on a guest that passed", async () => {
    const message =
      "This machine is handed over to a customer. Their access moves with it.";
    server.routes[CHECK] = () =>
      json({
        passed: true,
        checks: [{ name: "portal_machine", severity: "warn", message }],
      });
    await signInAs(ADMIN);
    await pressCreate();

    created.resolve(json({ id: "job-01", status: "pending" }));

    expect(await screen.findByText(message)).toBeInTheDocument();
  });
});
