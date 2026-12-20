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
import { MigrateWizard } from "./MigrateWizard";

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

/**
 * Fills the form for guest 101 on pve-01 and presses Create; `guestType` is
 * picked in place of the default, and `ready` awaited before Create.
 */
async function fillForm(guestType?: string, ready?: () => Promise<unknown>) {
  const user = userEvent.setup();
  const view = render(
    <QueryClientProvider client={queryClient}>
      <MigrateWizard />
    </QueryClientProvider>,
  );
  await user.click(screen.getByRole("button", { name: "New migration" }));
  // In order, the selects are the migration type, the source cluster, the
  // guest's type, the source node and the target.
  const SOURCE_CLUSTER = 1;
  const GUEST_TYPE = 2;
  const SOURCE_NODE = 3;
  await user.click(
    (await screen.findAllByRole("combobox"))[SOURCE_CLUSTER] as HTMLElement,
  );
  await user.click(await screen.findByRole("option", { name: CLUSTER }));
  await user.click(
    (await screen.findAllByRole("combobox"))[SOURCE_NODE] as HTMLElement,
  );
  await user.click(await screen.findByRole("option", { name: "pve-01" }));
  if (guestType !== undefined) {
    await user.click(
      (await screen.findAllByRole("combobox"))[GUEST_TYPE] as HTMLElement,
    );
    await user.click(await screen.findByRole("option", { name: guestType }));
  }
  await user.type(screen.getByPlaceholderText("100"), "101");
  await ready?.();
  return { user, view };
}

async function pressCreate(guestType?: string, ready?: () => Promise<unknown>) {
  const { user, view } = await fillForm(guestType, ready);
  const button = screen.getByRole("button", {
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
  server.routes["GET /api/v1/clusters"] = () =>
    json({
      items: [CLUSTER, "cluster02"].map((id) => ({ id, name: id })),
      total: 2,
    });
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

describe("MigrateWizard, creating a job and checking it", () => {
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

  // The app's toast reports a refused create; the wizard's own promise must
  // not reject unhandled beside it (vitest fails the file on one).
  it("reports a refused create once, through the app's toast, and checks nothing", async () => {
    await signInAs(ADMIN);
    await pressCreate();

    created.resolve(
      json({ error: "bad_request", message: "Refused for a reason" }, 400),
    );
    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith("Refused for a reason");
    });
    await flush();

    expect(toast.error).toHaveBeenCalledTimes(1);
    expect(server.times(CHECK)).toBe(0);
  });
});

describe("MigrateWizard, a container", () => {
  // As Proxmox's Migrate window: no live switch for a container, whose Mode
  // follows its state in the cluster's guest list; running, restart=1. A
  // suspended one is stopped, its checkpoint on disk.
  it.each([
    ["running", "Restart mode", true],
    ["suspended", "Offline", false],
  ])(
    "shows a %s container's mode and sends it",
    async (status, mode, online) => {
      let sent: Record<string, unknown> = {};
      server.routes[`GET /api/v1/clusters/${CLUSTER}/containers`] = () =>
        json({
          items: [{ id: "guest-01", vmid: 101, type: "lxc", status }],
          total: 1,
        });
      server.routes[CREATE] = (init) => {
        sent = (
          typeof init?.body === "string" ? JSON.parse(init.body) : {}
        ) as Record<string, unknown>;
        return created.promise;
      };
      await signInAs(ADMIN);
      await pressCreate("LXC container", () => screen.findByText(mode));

      expect(screen.queryByText("Live migration")).toBeNull();
      expect(sent).toMatchObject({ vm_type: "lxc", online });
    },
  );

  // A refused container list leaves the state unknown, and Create must not
  // default to offline for what may be a running container.
  it("holds Create while the container's state is unknown", async () => {
    server.routes[`GET /api/v1/clusters/${CLUSTER}/containers`] = () =>
      json({ error: "forbidden", message: "forbidden" }, 403);
    await signInAs(ADMIN);
    await fillForm("LXC container", () =>
      screen.findByText(/needs view:container/),
    );

    expect(
      screen.getByRole("button", { name: "Run pre-flight checks" }),
    ).toBeDisabled();
    expect(server.times(CREATE)).toBe(0);
  });
});

describe("MigrateWizard, the storage mapping", () => {
  // Proxmox's Migrate window offers a target only a store that takes the
  // guest's volumes: a store with no images content is not offered a VM's disks.
  it("offers a VM's disks only the target stores that take images", async () => {
    const store = (storage: string, content: string) => ({
      storage,
      type: "dir",
      content,
      active: true,
      enabled: true,
    });
    server.routes[`GET /api/v1/clusters/cluster02/storage`] = server.routes[
      `GET /api/v1/clusters/${CLUSTER}/storage`
    ] = () =>
      json({
        items: [store("store01", "images"), store("store02", "iso")],
        total: 2,
      });
    await signInAs(ADMIN);
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    render(
      <QueryClientProvider client={queryClient}>
        <MigrateWizard />
      </QueryClientProvider>,
    );
    await user.click(screen.getByRole("button", { name: "New migration" }));
    await user.click(
      (await screen.findAllByRole("combobox"))[0] as HTMLElement,
    );
    await user.click(
      await screen.findByRole("option", { name: "To another cluster" }),
    );
    await user.click(
      (await screen.findAllByRole("combobox"))[1] as HTMLElement,
    );
    await user.click(await screen.findByRole("option", { name: CLUSTER }));
    await user.click(
      (await screen.findAllByRole("combobox"))[2] as HTMLElement,
    );
    await user.click(await screen.findByRole("option", { name: "cluster02" }));
    await user.click(
      (await screen.findAllByText("Same name"))[0] as HTMLElement,
    );

    expect(
      await screen.findByRole("option", { name: /store01/ }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: /store02/ })).toBeNull();
  });
});

describe("MigrateWizard, to another cluster", () => {
  // From a source on 9.2.33 or later the wizard offers Proxmox's allow-new-uid,
  // off by default, as the guest's Migrate dialog does; on, the start asks for it.
  it("starts the job with allow_new_uid when the option is on", async () => {
    let started: unknown;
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
    server.routes["GET /api/v1/migrations/job-01"] = () =>
      json({
        id: "job-01",
        status: "pending",
        progress: 0,
        check_results: { passed: true, checks: [] },
      });
    // Held, so the wizard stays on its checks: the request is what is asserted.
    server.routes["POST /api/v1/migrations/job-01/execute"] = (init) => {
      started =
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      return deferred<Response>().promise;
    };
    await signInAs(ADMIN);
    const user = userEvent.setup();
    render(
      <QueryClientProvider client={queryClient}>
        <MigrateWizard />
      </QueryClientProvider>,
    );
    await user.click(screen.getByRole("button", { name: "New migration" }));
    // In order: the migration type, the source and target clusters, the guest's
    // type and the source node.
    const pick = async (index: number, option: string) => {
      await user.click(
        (await screen.findAllByRole("combobox"))[index] as HTMLElement,
      );
      await user.click(await screen.findByRole("option", { name: option }));
    };
    await pick(0, "To another cluster");
    await pick(1, CLUSTER);
    await pick(2, "cluster02");
    await pick(4, "pve-01");
    await user.type(screen.getByPlaceholderText("100"), "101");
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
      await screen.findByRole("button", { name: "Execute migration" }),
    );

    await waitFor(() => {
      expect(started).toEqual({ allow_new_uid: true });
    });
  });
});

// Each label names its field, for a screen reader and a click on the label.
it("names each field by its label", async () => {
  await signInAs(ADMIN);
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={queryClient}>
      <MigrateWizard />
    </QueryClientProvider>,
  );
  await user.click(screen.getByRole("button", { name: "New migration" }));
  await user.click(screen.getByLabelText("Migration type"));
  await user.click(
    await screen.findByRole("option", { name: "To another cluster" }),
  );

  for (const label of [
    "Source cluster",
    "Target cluster",
    "VMID",
    "Type",
    "Target VMID",
    "Source node",
    "Target node",
    "Live migration",
  ]) {
    expect(screen.getByLabelText(label)).toBeInTheDocument();
  }
});
