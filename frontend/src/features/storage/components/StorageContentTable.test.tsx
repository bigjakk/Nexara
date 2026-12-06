import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { clearTokens } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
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
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import type { User } from "@/types/api";
import { useAuthStore } from "@/stores/auth-store";
import type { StorageContentItem } from "../types/storage";
import { StorageContentTable } from "./StorageContentTable";

/**
 * "Delete selected" deletes the volumes one after another in a loop that nothing
 * stops: not leaving the page, and not a sign-out. Each is a volume deleted from
 * the storage, for good, so once the user who chose them has signed out, no
 * further DELETE may go out for it — least of all under whoever signs in next.
 */

const CLUSTER = "cluster01";
const STORAGE = "store01";
const VOLIDS = ["01", "02", "03"].map((n) => `${STORAGE}:vm-1${n}-disk-0`);

const ITEMS: StorageContentItem[] = VOLIDS.map((volid, i) => ({
  volid,
  format: "raw",
  size: 8_589_934_592,
  ctime: 1_700_000_000,
  content: "images",
  vmid: 101 + i,
}));

const del = (volid: string) =>
  `DELETE ${apiPath`/api/v1/clusters/${CLUSTER}/storage/${STORAGE}/content/${volid}`}`;

let server: FakeServer;
let firstDelete: ReturnType<typeof deferred<Response>>;
/** Who sent each DELETE after the first. */
let laterCallers: string[];

async function signInAs(user: User) {
  server.routes["POST /api/v1/auth/login"] = () => json(authResponse(user));
  await act(async () => {
    await useAuthStore
      .getState()
      .login({ email: user.email, password: "example-password" });
  });
}

async function deleteEverySelected() {
  const user = userEvent.setup();
  const view = render(
    <QueryClientProvider client={queryClient}>
      <StorageContentTable
        items={ITEMS}
        clusterId={CLUSTER}
        storageId={STORAGE}
        guests={[]}
      />
    </QueryClientProvider>,
  );
  await user.click(screen.getByRole("checkbox", { name: "Select all items" }));
  await user.click(screen.getByRole("button", { name: "Delete selected" }));
  // Disk images ask for their VMIDs to be typed.
  await user.type(await screen.findByRole("textbox"), "101, 102, 103");
  await user.click(screen.getByRole("button", { name: "Delete" }));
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
  vi.spyOn(window, "confirm").mockReturnValue(true);
  server = installFakeServer();
  server.routes["POST /api/v1/auth/logout"] = () =>
    new Response(null, { status: 204 });
  server.routes["POST /api/v1/auth/refresh"] = () => json({}, 401);
  firstDelete = deferred<Response>();
  laterCallers = [];
  VOLIDS.forEach((volid, i) => {
    server.routes[del(volid)] = (init) => {
      if (i === 0) return firstDelete.promise;
      laterCallers.push(callerOf(init));
      return json({
        upid: `UPID:pve-01:0000000${String(i)}:00000001:00000001:imgdel:101:admin@example.com:`,
        status: "ok",
      });
    };
  });
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  clearTokens();
  queryClient.clear();
  localStorage.clear();
  emptyPerSessionStores();
});

const FIRST_DONE = {
  upid: "UPID:pve-01:00000000:00000001:00000001:imgdel:101:admin@example.com:",
  status: "ok",
};

describe("StorageContentTable, deleting the selected volumes", () => {
  it("stops deleting when the session of the user who chose them ends", async () => {
    await signInAs(ADMIN);
    const view = await deleteEverySelected();
    await waitFor(() => {
      expect(server.times(del(VOLIDS[0] ?? ""))).toBe(1);
    });
    view.unmount(); // AppShell goes with the session; the loop does not

    await act(async () => {
      await useAuthStore.getState().logout();
    });
    await signInAs(VIEWER);
    firstDelete.resolve(json(FIRST_DONE)); // the delete that was already out finishes
    await flush();
    await flush();

    expect(server.times(del(VOLIDS[1] ?? ""))).toBe(0);
    expect(server.times(del(VOLIDS[2] ?? ""))).toBe(0);
    expect(laterCallers).toEqual([]);
  });

  it("control: deletes every selected volume when the session goes on", async () => {
    await signInAs(ADMIN);
    await deleteEverySelected();

    firstDelete.resolve(json(FIRST_DONE));
    await waitFor(() => {
      expect(server.times(del(VOLIDS[2] ?? ""))).toBe(1);
    });

    expect(server.times(del(VOLIDS[1] ?? ""))).toBe(1);
    expect(laterCallers.length).toBeGreaterThan(0);
    expect(laterCallers.every((c) => c === ADMIN.id)).toBe(true);
  });
});

// Deleting a volume takes delete:storage, and the selection exists only for
// that: without the grant the table offers neither.
describe("StorageContentTable, by grant", () => {
  it.each([
    ["view:storage", false],
    ["delete:storage", true],
  ])("offers selection and Delete to %s: %s", (permission, offered) => {
    grantPermissions(permission);
    renderWithProviders(
      <StorageContentTable
        items={ITEMS}
        clusterId={CLUSTER}
        storageId={STORAGE}
        guests={[]}
      />,
    );

    expect(
      screen.queryByRole("checkbox", { name: "Select all items" }) !== null,
    ).toBe(offered);
    expect(
      screen.queryByRole("checkbox", { name: `Select ${VOLIDS[0] ?? ""}` }) !==
        null,
    ).toBe(offered);
    expect(
      screen.queryByRole("button", { name: `Delete ${VOLIDS[0] ?? ""}` }) !==
        null,
    ).toBe(offered);
  });
});

// Proxmox refuses a disk image whose guest exists, except on a local store
// when that guest lives on another node.
describe("StorageContentTable, disks of existing guests", () => {
  const guestOn = (node: string) => [
    { vmid: 101, name: "linux01", node_id: node },
  ];
  it.each([
    ["shared store", true, guestOn("node-a"), "blocked"],
    ["local store, guest on this node", false, guestOn("node-a"), "blocked"],
    ["local store, guest on another node", false, guestOn("node-b"), "allowed"],
    ["guests not loaded yet", true, undefined, "blocked"],
  ])("%s", (_name, shared, guests, expectation) => {
    grantPermissions("delete:storage");
    renderWithProviders(
      <StorageContentTable
        items={ITEMS.slice(0, 1)}
        clusterId={CLUSTER}
        storageId={STORAGE}
        guests={guests}
        shared={shared}
        nodeId="node-a"
      />,
    );
    const offered =
      screen.queryByRole("button", { name: `Delete ${VOLIDS[0] ?? ""}` }) !==
      null;
    expect(offered).toBe(expectation === "allowed");
    expect(
      screen.queryByRole("checkbox", { name: `Select ${VOLIDS[0] ?? ""}` }) !==
        null,
    ).toBe(expectation === "allowed");
  });
});

// A PBS store's backup shows its notes, protection, encryption and last
// verification, as Proxmox's BackupView does; the listing gives them all.
describe("StorageContentTable, a backup's attributes", () => {
  it("shows a PBS backup's notes, protection, encryption and verification", () => {
    grantPermissions("view:storage");
    renderWithProviders(
      <StorageContentTable
        items={[
          {
            volid: "store01:backup/vm/101/2026-11-01T00:00:00Z",
            format: "pbs-vm",
            size: 1024,
            ctime: 1_700_000_000,
            content: "backup",
            vmid: 101,
            notes: "linux01 before upgrade",
            protected: true,
            encrypted: true,
            verify_state: "ok",
            encryption_fingerprint:
              "aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99",
            verified_at: 1_700_000_000,
          },
        ]}
        clusterId={CLUSTER}
        storageId={STORAGE}
        guests={[]}
        pbs
      />,
    );
    const row = screen.getByRole("row", { name: /store01:backup/ });
    expect(row).toHaveTextContent("linux01 before upgrade");
    expect(
      within(row).getByRole("img", { name: "Protected" }),
    ).toBeInTheDocument();
    expect(row).toHaveTextContent("Yes");
    expect(row).toHaveTextContent("OK");
    // Older than 30 days: the warning, and Proxmox's wording for it.
    expect(
      within(row).getByLabelText("Verified over 30 days ago"),
    ).toBeVisible();
    expect(
      within(row).getByTitle(/^Last verify task over 30 days ago: /),
    ).toBeInTheDocument();
    expect(
      within(row).getByTitle("Key fingerprint aa:bb:cc:dd:ee:ff:00:11"),
    ).toBeInTheDocument();
  });
});
