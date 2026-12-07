import { afterEach, describe, expect, it, vi, beforeEach } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { QueryClient } from "@tanstack/react-query";

import { ClusterACMETab } from "./ClusterACMETab";
import { ApiClientError } from "@/lib/api-client";
import { createAppQueryClient } from "@/test/app-query-client";
import { deferred } from "@/test/fake-server";
import {
  type UserEvent,
  expectNoToast,
  expectOneToast,
  expectSilence,
  heldOnce,
  row,
} from "@/test/late-save-kit";
import {
  SESSION_ENDS,
  signInAsAdmin,
  signOutForGood,
  toastsRaised,
} from "@/test/late-toast-sessions";
import {
  DENIED,
  denied,
  flushInAct as flush,
  waitForSuccess,
} from "@/test/save-outcome-kit";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import type { NodeACMEConfig } from "@/features/acme/api/acme-queries";

/**
 * The tab does not use useSaveOutcome: saveDomain settles its save itself, with
 * a mounted flag, a generation for the dialog and node it was sent from, and the
 * session (sessionScope). The first block is what a save carries (slot, digest,
 * pin); the rest is who hears of its answer, wherever the tab is by then.
 * Wherever a toast is asserted the tab is on the app's own client
 * (test/app-query-client.ts), where the global toast exists.
 */

const CLUSTER = "cccccccc-0000-0000-0000-000000000002";
const NODE = "pve-01";
const NODES_PATH = `/api/v1/clusters/${CLUSTER}/nodes`;
const CONFIG_PATH = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}/acme-config`;

const listMock = vi.fn();
const getMock = vi.fn();
const putMock = vi.fn();
const postMock = vi.fn();

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock({
    list: (path: string) => listMock(path) as unknown,
    get: (path: string) => getMock(path) as unknown,
    put: (path: string, body: unknown) => putMock(path, body) as unknown,
    post: (path: string, body: unknown) => postMock(path, body) as unknown,
  }),
);

// Whether the user may manage certificates, which every write here takes.
let mockCanManage = true;
// manage:cluster, which Upload and Delete of a custom certificate need as well.
let mockCanManageCluster = true;
vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({
    canManage: (resource: string) =>
      mockCanManage && (resource !== "cluster" || mockCanManageCluster),
  }),
}));

// The app's mutation-error net toasts through sonner, so this one mock sees every
// toast a run can raise, of any kind: "toasts nothing" is not satisfied by a
// success or a warning.
vi.mock("sonner", async () =>
  (await import("@/test/mocks")).everyKindOfToastMock(),
);

const NODE_2 = "pve-02";
const CONFIG_PATH_2 = `/api/v1/clusters/${CLUSTER}/nodes/${NODE_2}/acme-config`;
const NODE_0 = "pve-00";
const CONFIG_PATH_0 = `/api/v1/clusters/${CLUSTER}/nodes/${NODE_0}/acme-config`;
// What the server says to a stale digest, and what the dialog adds: its fields
// do not reload, so saving again overwrites.
const STALE =
  "The node's configuration changed since it was read — reload and try again.";
const SAVING_AGAIN =
  "Saving again will overwrite the node's current configuration with the values shown here.";
const CONNECTION_FAILED =
  "The save request failed — check your connection and try again.";

/** Two domains on the first node, at digest d1. */
const TWO_DOMAINS: NodeACMEConfig = {
  acmedomain0: "domain=node1.example.com",
  acmedomain1: "domain=node2.example.com",
  digest: "d1",
};
const later = (digest: string): NodeACMEConfig => ({ ...TWO_DOMAINS, digest });

/** The toast a save of a domain (the first, unless said) on the first node leaves when it fails late. */
function failedToast(message: string, domain = "node1.example.com"): string {
  return `Saving the ACME domain ${domain} on ${NODE} failed: ${message}`;
}

const conflict = () =>
  new ApiClientError(409, { error: "conflict", message: STALE });
const badGateway = () => new ApiClientError(502, { error: "bad", message: "" });

/**
 * The tab on `qc`. The default is a bare client with no mutation-error net,
 * enough for what is shown on screen; a test that asserts a toast, or the lack
 * of one, passes createAppQueryClient(), since on a bare one "no toast" passes
 * with the hook's opt-out removed.
 */
function renderTab(
  qc: QueryClient = createTestQueryClient({ keepCache: true }),
) {
  return {
    qc,
    ...renderWithProviders(<ClusterACMETab clusterId={CLUSTER} />, {
      client: qc,
      router: false,
    }),
  };
}

/** Opens the edit dialog on the nth configured domain, defaulting to the first. */
async function openEdit(user: UserEvent, index = 0) {
  const rows = await screen.findAllByRole("button", { name: "Edit" });
  const edit = rows[index];
  if (!edit) throw new Error(`no Edit button at index ${String(index)}`);
  await user.click(edit);
}

function configGets() {
  return getMock.mock.calls.filter((c) => c[0] === CONFIG_PATH);
}

/** The body of the nth PUT. */
function sentBody(n = 0): NodeACMEConfig {
  return putMock.mock.calls[n]?.[1] as NodeACMEConfig;
}

/**
 * Serves the node list, and an acme-config read per GET in turn (an Error
 * rejects), the last repeating: a test that only cares about the first read
 * passes one.
 */
function serve(reads: (NodeACMEConfig | Error)[]) {
  listMock.mockImplementation((path: string) =>
    path === NODES_PATH
      ? Promise.resolve([{ name: NODE, node_name: NODE }])
      : Promise.resolve([]),
  );
  let call = 0;
  getMock.mockImplementation((path: string) => {
    if (path !== CONFIG_PATH) return Promise.resolve(null);
    const read = reads[Math.min(call, reads.length - 1)];
    call += 1;
    return read instanceof Error ? Promise.reject(read) : Promise.resolve(read);
  });
}

/** Picks the Node certificates view and waits for the first config read. */
async function openCertificatesTab(user: UserEvent) {
  await user.click(screen.getByRole("button", { name: "Node certificates" }));
  await waitFor(() => {
    expect(getMock).toHaveBeenCalledWith(CONFIG_PATH);
  });
}

async function typeDomainAndSave(user: UserEvent, domain: string) {
  await user.type(screen.getByPlaceholderText("node1.example.com"), domain);
  await user.click(screen.getByRole("button", { name: "Save" }));
}

async function pressSave(user: UserEvent) {
  await user.click(screen.getByRole("button", { name: "Save" }));
}

beforeEach(() => {
  vi.resetAllMocks();
  putMock.mockResolvedValue({ status: "ok" });
  mockCanManage = true;
  mockCanManageCluster = true;
});

describe("ClusterACMETab node certificates view", () => {
  // Adding a domain takes manage:certificate: only then does an empty list
  // suggest it.
  it.each([
    [false, "No ACME domains configured."],
    [
      true,
      "No ACME domains configured. Add a domain before ordering certificates.",
    ],
  ])(
    "with no domains and manage:certificate %s, says %j",
    async (manages, text) => {
      mockCanManage = manages;
      serve([{ digest: "d1" }]);
      renderTab();

      expect(await screen.findByText(text)).toBeInTheDocument();
    },
  );

  // A role may view certificates without being able to list nodes: the view
  // then has no node to ask, and must not report that as "none found".
  it("says the node list could not be read instead of reporting no certificates", async () => {
    listMock.mockImplementation((path: string) =>
      path === NODES_PATH ? Promise.reject(denied()) : Promise.resolve([]),
    );
    getMock.mockResolvedValue(null);
    renderTab();

    expect(
      await screen.findByText(/nodes could not be read, so there is no node/),
    ).toBeInTheDocument();
    expect(
      screen.queryByText("No certificates found on this node."),
    ).toBeNull();
  });
});

describe("ClusterACMETab domain save", () => {
  it("sends the config digest and never the cached ACME account", async () => {
    const user = userEvent.setup();
    serve([{ acme: "account=acme-account-01", digest: "d1" }]);
    renderTab();
    await openCertificatesTab(user);

    await user.click(screen.getByRole("button", { name: /Add domain/ }));
    await typeDomainAndSave(user, "node1.example.com");

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(sentBody().digest).toBe("d1");
    expect(sentBody().acmedomain0).toBe("domain=node1.example.com");
    // The account rode along on every domain save and wrote the cached copy
    // back over whatever Proxmox actually had.
    expect(sentBody()).not.toHaveProperty("acme");
  });

  it("resolves an added domain's slot against the config the digest came from", async () => {
    const user = userEvent.setup();
    // The read behind the open dialog shows slot 1 free; the refetch that
    // opening the dialog triggers shows another operator has taken it. The save
    // must land on slot 2, not overwrite them with a digest that now matches.
    serve([
      { acmedomain0: "node1.example.com", digest: "d1" },
      {
        acmedomain0: "node1.example.com",
        acmedomain1: "node2.example.com",
        digest: "d2",
      },
    ]);
    renderTab();
    await openCertificatesTab(user);

    await user.click(screen.getByRole("button", { name: /Add domain/ }));
    expect(await screen.findByText("node2.example.com")).toBeInTheDocument();
    await typeDomainAndSave(user, "node3.example.com");

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(sentBody().digest).toBe("d2");
    expect(sentBody().acmedomain2).toBe("domain=node3.example.com");
    expect(sentBody()).not.toHaveProperty("acmedomain1");
  });

  it("keeps an edited domain's own digest instead of refreshing it underneath", async () => {
    const user = userEvent.setup();
    // Only an add refetches on open: an edit's fields come from the config on
    // screen, so a newer digest under them would let the compare-and-swap pass
    // and overwrite a version of the slot the operator never saw.
    serve([
      { acmedomain0: "domain=node1.example.com", digest: "d1" },
      { acmedomain0: "domain=node2.example.com", digest: "d2" },
    ]);
    renderTab();
    await openCertificatesTab(user);

    expect(await screen.findByText("node1.example.com")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Edit" }));
    // Before the save: afterwards its own invalidation refetches legitimately.
    expect(configGets()).toHaveLength(1);

    await pressSave(user);

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(sentBody().digest).toBe("d1");
    expect(sentBody().acmedomain0).toBe("domain=node1.example.com");
  });

  it("refuses to save while the node config is unread", async () => {
    const user = userEvent.setup();
    // Unread, the free-slot scan answers 0 and no digest is attached, so the
    // write would blindly overwrite acmedomain0 with the check switched off.
    serve([badGateway()]);
    renderTab();
    await openCertificatesTab(user);

    await user.click(screen.getByRole("button", { name: /Add domain/ }));
    await user.type(
      screen.getByPlaceholderText("node1.example.com"),
      "node1.example.com",
    );

    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await pressSave(user);
    expect(putMock).not.toHaveBeenCalled();
  });

  it("reports a dropped connection rather than failing silently", async () => {
    const user = userEvent.setup();
    serve([{ digest: "d1" }]);
    // describeError returns "" for a TypeError, and the hook has opted out of
    // the global toast: without a fallback this renders as nothing.
    putMock.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    renderTab();
    await openCertificatesTab(user);

    await user.click(screen.getByRole("button", { name: /Add domain/ }));
    await typeDomainAndSave(user, "node1.example.com");

    expect(
      await screen.findByText(/check your connection and try again/),
    ).toBeInTheDocument();
  });

  // A refetch can land under an open edit: a WebSocket reconnect invalidates
  // every active query, and so does ordering or renewing a certificate. Read live
  // at save time, the digest would move to d2 while the form still showed the d1
  // values, and the compare-and-swap would pass and destroy the change behind d2.
  // A failed one flips the query to "error" and keeps the data, so gating Save
  // on isSuccess would strand every edit on a node whose six slots are full.
  const REFETCHES: [name: string, next: NodeACMEConfig | Error][] = [
    [
      "a refetch that finds a newer digest",
      { acmedomain0: "domain=node2.example.com", digest: "d2" },
    ],
    ["a refetch that fails", badGateway()],
  ];
  it.each(REFETCHES)(
    "saves an edit with the digest it was opened with after %s",
    async (_, next) => {
      const user = userEvent.setup();
      serve([{ acmedomain0: "domain=node1.example.com", digest: "d1" }, next]);
      const { qc } = renderTab();
      await openCertificatesTab(user);
      await openEdit(user);

      await qc.invalidateQueries();
      await waitFor(() => {
        expect(configGets()).toHaveLength(2);
      });
      if (!(next instanceof Error)) {
        expect(
          await screen.findByText("node2.example.com"),
        ).toBeInTheDocument();
      }

      expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
      await pressSave(user);
      await waitFor(() => {
        expect(putMock).toHaveBeenCalledTimes(1);
      });
      expect(sentBody().digest).toBe("d1");
    },
  );

  // The one thing allowed to move a pinned digest is a conflict the operator has
  // been shown: without that, an edit could never be retried. The dialog stays
  // open carrying what was typed and says that saving again overwrites, so the
  // retry is deliberate, not made on the operator's behalf. An add takes its
  // digest from the newest read, which includes the one opening the dialog.
  const CONFLICTS: [
    name: string,
    reads: NodeACMEConfig[],
    start: (user: UserEvent) => Promise<void>,
    readsAfter: number,
    retryDigest: string,
  ][] = [
    [
      "an edit",
      [TWO_DOMAINS, later("d2")],
      async (user) => {
        await openEdit(user);
        await pressSave(user);
      },
      2,
      "d2",
    ],
    [
      "an add",
      [{ digest: "d1" }, { digest: "d2" }, { digest: "d3" }],
      async (user) => {
        await user.click(screen.getByRole("button", { name: /Add domain/ }));
        await typeDomainAndSave(user, "node1.example.com");
      },
      3,
      "d3",
    ],
  ];
  it.each(CONFLICTS)(
    "answers a conflict on %s in the dialog with the note that saving again overwrites, reads the node again and re-pins the digest for the retry",
    async (_, reads, start, readsAfter, retryDigest) => {
      const user = userEvent.setup();
      serve(reads);
      putMock.mockRejectedValueOnce(conflict());
      renderTab(createAppQueryClient());
      await openCertificatesTab(user);
      await start(user);

      const dialog = screen.getByRole("dialog");
      expect(await within(dialog).findByText(STALE)).toBeInTheDocument();
      expect(within(dialog).getByText(SAVING_AGAIN)).toBeInTheDocument();
      expect(
        within(dialog).getByPlaceholderText("node1.example.com"),
      ).toHaveValue("node1.example.com");
      expect(putMock).toHaveBeenCalledTimes(1);
      await waitFor(() => {
        expect(configGets()).toHaveLength(readsAfter);
      });

      await pressSave(user);
      await waitFor(() => {
        expect(putMock).toHaveBeenCalledTimes(2);
      });
      expect(sentBody(1).digest).toBe(retryDigest);
      await flush();
      expectNoToast();
    },
  );

  it("holds the pin when the conflict refetch itself fails", async () => {
    const user = userEvent.setup();
    // A failed refetch RETAINS the last successful data, so re-pinning on
    // `res.data` alone can never fail: it would move the pin to d2, a change
    // this dialog never saw, and the retry would overwrite it.
    serve([
      { acmedomain0: "domain=node1.example.com", digest: "d1" },
      { acmedomain0: "domain=node2.example.com", digest: "d2" },
      badGateway(),
    ]);
    putMock.mockRejectedValueOnce(conflict());
    const { qc } = renderTab();
    await openCertificatesTab(user);
    await openEdit(user);

    // The cache moves to d2 behind the open dialog, which still shows d1's
    // values; the conflict refetch that follows cannot replace it.
    await qc.invalidateQueries();
    await waitFor(() => {
      expect(configGets()).toHaveLength(2);
    });

    await pressSave(user);
    expect(await screen.findByText(STALE)).toBeInTheDocument();
    await waitFor(() => {
      expect(configGets()).toHaveLength(3);
    });

    await pressSave(user);
    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(2);
    });
    expect(sentBody(1).digest).toBe("d1");
  });

  it("does not let one dialog's conflict refetch re-pin the next dialog", async () => {
    const user = userEvent.setup();
    // The conflict refetch is async and tied to nothing about the dialog that
    // fired it: cancelling and opening another row while it is in flight must
    // not land its digest on a pin just set to match different values.
    listMock.mockImplementation((path: string) =>
      path === NODES_PATH
        ? Promise.resolve([{ name: NODE, node_name: NODE }])
        : Promise.resolve([]),
    );
    let releaseRefetch: (() => void) | undefined;
    let call = 0;
    getMock.mockImplementation((path: string) => {
      if (path !== CONFIG_PATH) return Promise.resolve(null);
      call += 1;
      if (call === 1) return Promise.resolve(TWO_DOMAINS);
      return new Promise((resolve) => {
        releaseRefetch = () => {
          resolve(later("d3"));
        };
      });
    });
    putMock.mockRejectedValueOnce(conflict());
    renderTab();
    await openCertificatesTab(user);

    // First dialog: slot 0. Save conflicts and leaves a refetch hanging.
    await openEdit(user);
    await pressSave(user);
    expect(await screen.findByText(STALE)).toBeInTheDocument();
    await waitFor(() => {
      expect(configGets()).toHaveLength(2);
    });

    // Second dialog: slot 1, pinned to the read still on screen.
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await openEdit(user, 1);
    releaseRefetch?.();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
    });

    await pressSave(user);
    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(2);
    });
    expect(sentBody(1).acmedomain1).toBe("domain=node2.example.com");
    expect(sentBody(1).digest).toBe("d1");
  });
});

// ── Who hears of a save's answer ────────────────────────────────────────────

/** Opens the nth row's edit dialog and saves it, with the request held. */
async function saveHeld(user: UserEvent, index = 0) {
  const held = heldOnce(putMock);
  await openEdit(user, index);
  await pressSave(user);
  expect(
    await screen.findByRole("button", { name: "Saving..." }),
  ).toBeDisabled();
  return held;
}

async function cancelDialog(user: UserEvent) {
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  await waitFor(() => {
    expect(screen.queryByRole("dialog")).toBeNull();
  });
}

/** Cancel, then another tab: the tab is gone, the dialog with it. */
async function leaveForAccounts(user: UserEvent) {
  await cancelDialog(user);
  await user.click(screen.getByRole("button", { name: "Accounts" }));
  expect(screen.queryByText("ACME domains")).toBeNull();
}

/** The page is left with the dialog open. */
function leavePage() {
  cleanup();
  return Promise.resolve();
}

/** The tab is back, with a dialog of its own open, before the save lands. */
async function returnAndOpenSecond(user: UserEvent) {
  await user.click(screen.getByRole("button", { name: "Node certificates" }));
  await openEdit(user, 1);
  return screen.findByRole("dialog");
}

describe("a save that settles while the tab is still showing it", () => {
  it("shows a failure in the dialog, which stays open, with no toast and no note, and lets the same dialog save again", async () => {
    const user = userEvent.setup();
    serve([TWO_DOMAINS, later("d2")]);
    putMock.mockRejectedValueOnce(denied());
    renderTab(createAppQueryClient());
    await openCertificatesTab(user);
    await openEdit(user);
    await pressSave(user);

    const dialog = screen.getByRole("dialog");
    expect(await within(dialog).findByText(DENIED)).toBeInTheDocument();
    expect(dialog).toHaveAttribute("data-state", "open");
    // The card behind it does not carry a second copy.
    expect(screen.getAllByText(DENIED)).toHaveLength(1);
    await flush();
    expectNoToast();
    // The note is for a conflict, which reads the node again; no other failure does.
    expect(within(dialog).queryByText(SAVING_AGAIN)).toBeNull();
    expect(configGets()).toHaveLength(1);

    await pressSave(user);
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(putMock).toHaveBeenCalledTimes(2);
    await flush();
    expectNoToast();
  });

  it("shows a failure that lands after Cancel on the card, and toasts nothing", async () => {
    const user = userEvent.setup();
    serve([TWO_DOMAINS]);
    renderTab(createAppQueryClient());
    await openCertificatesTab(user);

    const held = await saveHeld(user);
    await cancelDialog(user);
    held.reject(denied());

    expect(await screen.findByText(DENIED)).toBeInTheDocument();
    await flush();
    expectNoToast();
  });
});

describe("a save that settles after its dialog was replaced", () => {
  /** The first row's save held, its dialog cancelled and the second row's open. */
  async function replaced(user: UserEvent) {
    serve([TWO_DOMAINS, later("d2")]);
    const view = renderTab(createAppQueryClient());
    await openCertificatesTab(user);
    const held = await saveHeld(user);
    await cancelDialog(user);
    await openEdit(user, 1);
    const second = await screen.findByRole("dialog");
    return { ...view, held, second };
  }

  it("toasts a failure, naming what it was for, and shows it neither in the newer dialog nor on the card", async () => {
    const user = userEvent.setup();
    const { held, second } = await replaced(user);

    held.reject(denied());

    await expectOneToast(failedToast(DENIED));
    expect(second).toHaveAttribute("data-state", "open");
    expect(screen.queryByText(DENIED)).toBeNull();
    // Its Save is its own, not held on "Saving..." by the older dialog's.
    expect(within(second).getByRole("button", { name: "Save" })).toBeEnabled();
    // And it does not turn up on the card once that dialog is closed.
    await cancelDialog(user);
    expect(screen.queryByText(DENIED)).toBeNull();
  });

  it("does not close the newer dialog when it succeeds, and toasts nothing", async () => {
    const user = userEvent.setup();
    const { qc, held, second } = await replaced(user);

    held.resolve({ status: "ok" });
    await waitForSuccess(qc);

    expect(second).toBeInTheDocument();
    expect(second).toHaveAttribute("data-state", "open");
    expect(within(second).getByDisplayValue("node2.example.com")).toBeVisible();
    expectNoToast();
    expect(putMock).toHaveBeenCalledTimes(1);
  });

  it("toasts a stale-digest refusal, and neither reads the node again nor moves the newer dialog's pin", async () => {
    const user = userEvent.setup();
    const { held, second } = await replaced(user);
    const before = configGets().length;

    held.reject(conflict());

    await expectOneToast(failedToast(STALE));
    expect(configGets()).toHaveLength(before);
    // The conflict is not the newer dialog's: no note of it there.
    expect(within(second).queryByText(SAVING_AGAIN)).toBeNull();
    expect(within(second).queryByText(STALE)).toBeNull();

    // Its own save still goes out against the read it was opened from.
    await user.click(within(second).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(2);
    });
    expect(sentBody(1).acmedomain1).toBe("domain=node2.example.com");
    expect(sentBody(1).digest).toBe("d1");
  });
});

/** Two nodes: the second holds one domain of its own, at digest d9. */
function serveTwoNodes() {
  listMock.mockImplementation((path: string) =>
    path === NODES_PATH
      ? Promise.resolve([
          { name: NODE, node_name: NODE },
          { name: NODE_2, node_name: NODE_2 },
        ])
      : Promise.resolve([]),
  );
  getMock.mockImplementation((path: string) => {
    if (path === CONFIG_PATH) return Promise.resolve(TWO_DOMAINS);
    if (path === CONFIG_PATH_2) {
      return Promise.resolve({
        acmedomain0: "domain=node3.example.com",
        digest: "d9",
      });
    }
    return Promise.resolve(null);
  });
}

/**
 * One node, pve-01, until the function this returns lets another that sorts
 * before it, pve-00, into the list. The tab was never told to use pve-01: it is
 * its first node, and it follows the list.
 */
function serveNodeThatSortsFirst() {
  let nodes = [{ name: NODE, node_name: NODE }];
  listMock.mockImplementation((path: string) =>
    path === NODES_PATH ? Promise.resolve(nodes) : Promise.resolve([]),
  );
  getMock.mockImplementation((path: string) => {
    if (path === CONFIG_PATH) return Promise.resolve(TWO_DOMAINS);
    if (path === CONFIG_PATH_0) {
      return Promise.resolve({
        acmedomain0: "domain=zero.example.com",
        digest: "d0",
      });
    }
    return Promise.resolve(null);
  });
  return async (qc: QueryClient) => {
    nodes = [
      { name: NODE_0, node_name: NODE_0 },
      { name: NODE, node_name: NODE },
    ];
    await act(async () => {
      await qc.invalidateQueries({
        queryKey: ["clusters", CLUSTER, "nodes"],
        exact: true,
      });
    });
    // The tab is on pve-00 now: its domain is what the card behind shows.
    expect(await screen.findByText("zero.example.com")).toBeInTheDocument();
  };
}

// certNode follows the node list while the selector is unused, so it moves
// without anyone choosing when a node that sorts first joins; either way a save
// still out to the node left behind is no longer what the card shows, and is
// let go of the way a new dialog lets go of it.
describe("a save that settles after the tab moved to another node", () => {
  const MOVES: [
    name: string,
    serveAndMove: () => (user: UserEvent, qc: QueryClient) => Promise<void>,
    shows: string,
  ][] = [
    [
      "the selector choosing it",
      () => {
        serveTwoNodes();
        return async (user) => {
          await user.click(screen.getByRole("combobox"));
          await user.click(await screen.findByRole("option", { name: NODE_2 }));
          expect(
            await screen.findByText("node3.example.com"),
          ).toBeInTheDocument();
        };
      },
      "node3.example.com",
    ],
    [
      "the node list moving it",
      () => {
        const joins = serveNodeThatSortsFirst();
        return (_, qc) => joins(qc);
      },
      "zero.example.com",
    ],
  ];

  it.each(MOVES)(
    "toasts a failure, naming the node it was sent to, and gives the new node's card none of it, after %s",
    async (_, serveAndMove, shows) => {
      const user = userEvent.setup();
      const move = serveAndMove();
      const qc = createAppQueryClient();
      renderTab(qc);
      await openCertificatesTab(user);

      const held = await saveHeld(user);
      await cancelDialog(user);
      await move(user, qc);
      held.reject(denied());

      await expectOneToast(failedToast(DENIED));
      expect(screen.getByText(shows)).toBeInTheDocument();
      expect(screen.queryByText(DENIED)).toBeNull();
    },
  );

  // While a dialog is open it is the surface for what it sent, and its pin
  // refuses a send to the node now shown. Letting go of its save under it would
  // take its answer away.
  it.each([
    ["fails", "its failure shows there and is not toasted"],
    ["succeeds", "its success closes it"],
  ])(
    "leaves the save of a dialog that is still open to the dialog when it %s: %s",
    async (answer) => {
      const user = userEvent.setup();
      const joins = serveNodeThatSortsFirst();
      const qc = createAppQueryClient();
      renderTab(qc);
      await openCertificatesTab(user);

      const held = await saveHeld(user, 1);
      await joins(qc);
      if (answer === "fails") {
        held.reject(denied());
        const dialog = screen.getByRole("dialog");
        expect(await within(dialog).findByText(DENIED)).toBeInTheDocument();
        expect(dialog).toHaveAttribute("data-state", "open");
      } else {
        held.resolve({ status: "ok" });
        await waitFor(() => {
          expect(screen.queryByRole("dialog")).toBeNull();
        });
      }
      await flush();
      expectNoToast();
    },
  );

  // And once it has moved the tab is the same tab: it lets go of a save when the
  // node changes, not each time a dialog closes.
  it("answers a save of the node now shown, cancelled while it was out, on the card as anywhere else", async () => {
    const user = userEvent.setup();
    const joins = serveNodeThatSortsFirst();
    const qc = createAppQueryClient();
    renderTab(qc);
    await openCertificatesTab(user);
    await joins(qc);

    const held = await saveHeld(user);
    await cancelDialog(user);
    held.reject(denied());

    expect(await screen.findByText(DENIED)).toBeInTheDocument();
    await flush();
    expectNoToast();
  });

  it("judges what a dialog left behind when it closes: a failure after that is toasted, not put on the new node's card", async () => {
    const user = userEvent.setup();
    const joins = serveNodeThatSortsFirst();
    const qc = createAppQueryClient();
    renderTab(qc);
    await openCertificatesTab(user);

    const held = await saveHeld(user, 1);
    await joins(qc);
    await cancelDialog(user);
    held.reject(denied());

    await expectOneToast(failedToast(DENIED, "node2.example.com"));
    expect(screen.queryByText(DENIED)).toBeNull();
  });
});

describe("a save that settles after the tab was left", () => {
  const LEFT: [
    name: string,
    leave: (user: UserEvent) => Promise<void>,
    failure: unknown,
    said: string,
  ][] = [
    ["Cancel and another tab", leaveForAccounts, denied(), DENIED],
    ["the page being left with the dialog open", leavePage, denied(), DENIED],
    [
      "Escape and another tab, for a request that got no answer",
      async (user) => {
        await user.keyboard("{Escape}");
        await waitFor(() => {
          expect(screen.queryByRole("dialog")).toBeNull();
        });
        await user.click(screen.getByRole("button", { name: "Accounts" }));
      },
      // How fetch rejects when the connection drops: describeError has no words for it.
      new TypeError("Failed to fetch"),
      CONNECTION_FAILED,
    ],
  ];
  it.each(LEFT)(
    "toasts the failure that comes after %s, once, naming the node and the domain",
    async (_, leave, failure, said) => {
      const user = userEvent.setup();
      serve([TWO_DOMAINS]);
      renderTab(createAppQueryClient());
      await openCertificatesTab(user);

      const held = await saveHeld(user);
      await leave(user);
      expect(screen.queryByText("ACME domains")).toBeNull();
      held.reject(failure);

      await expectOneToast(failedToast(said));
      expect(putMock).toHaveBeenCalledTimes(1);
    },
  );

  it("toasts a stale-digest refusal, and does not read the node again", async () => {
    const user = userEvent.setup();
    serve([TWO_DOMAINS, later("d2")]);
    renderTab(createAppQueryClient());
    await openCertificatesTab(user);

    const held = await saveHeld(user);
    await leaveForAccounts(user);
    const before = configGets().length;
    held.reject(conflict());

    // A live conflict reads the node again to re-pin; a tab that is gone has no
    // dialog to re-pin.
    await expectOneToast(failedToast(STALE));
    expect(configGets()).toHaveLength(before);
  });

  it.each(["fails", "succeeds"])(
    "when it %s, leaves alone the dialog the tab opened on its return and shows nothing of it there",
    async (answer) => {
      const user = userEvent.setup();
      serve([TWO_DOMAINS]);
      const { qc } = renderTab(createAppQueryClient());
      await openCertificatesTab(user);

      const held = await saveHeld(user);
      await leaveForAccounts(user);
      const second = await returnAndOpenSecond(user);

      if (answer === "fails") {
        held.reject(denied());
        await expectOneToast(failedToast(DENIED));
        expect(screen.queryByText(DENIED)).toBeNull();
        expect(
          within(second).getByRole("button", { name: "Save" }),
        ).toBeEnabled();
      } else {
        held.resolve({ status: "ok" });
        await waitForSuccess(qc);
        expect(
          within(second).getByDisplayValue("node2.example.com"),
        ).toBeVisible();
        expectNoToast();
      }
      expect(second).toHaveAttribute("data-state", "open");
    },
  );
});

// isPending, and the Save button that reads it, trails a click by a task:
// TanStack tells its observers on a timer. Two clicks inside that task reach
// saveDomain with the button still enabled, and sent two requests carrying the
// same digest; the second is refused as stale because of the first, a conflict
// the operator caused. The clicks below are fired back to back with nothing
// awaited between them, which is how two get in.

/**
 * Lets queued promise callbacks run until `done` (or, with no `done`, for a few
 * hundred hops, longer than any chain of them here), and nothing else: no timer
 * fires, so TanStack has not yet told React what the save did, and the Save
 * button is still the one the last click found. The request itself is a few hops
 * behind the click, since a mutation awaits its onMutate first.
 */
async function microtasksUntil(done: () => boolean = () => false) {
  for (let hops = 0; hops < 300 && !done(); hops += 1) {
    await Promise.resolve();
  }
}

describe("a Save pressed twice before the button has been disabled", () => {
  it("sends one request, and shows its failure in the dialog", async () => {
    const user = userEvent.setup();
    serve([TWO_DOMAINS]);
    const held = heldOnce(putMock);
    renderTab(createAppQueryClient());
    await openCertificatesTab(user);
    await openEdit(user);

    const save = screen.getByRole("button", { name: "Save" });
    fireEvent.click(save);
    // The premise: the first click has not reached the button yet. If React
    // were told at once, the second click would find it disabled, and this
    // would pass with no guard at all.
    expect(save).toBeEnabled();
    fireEvent.click(save);
    await microtasksUntil();
    expect(putMock).toHaveBeenCalledTimes(1);

    held.reject(denied());
    const dialog = screen.getByRole("dialog");
    expect(await within(dialog).findByText(DENIED)).toBeInTheDocument();
    await flush();
    expect(putMock).toHaveBeenCalledTimes(1);
    expectNoToast();
  });

  // The guard is released in each handler, each by a line of its own, and each
  // needs its own proof. A newer dialog's Save stays open while an older
  // dialog's save is out (so its first click goes out), and the older answer
  // must not release the guard on the newer one.
  const OLDER_ANSWERS: [
    name: string,
    answer: (older: ReturnType<typeof deferred<unknown>>) => void,
    afterwards: () => Promise<void>,
  ][] = [
    [
      "failure",
      (older) => {
        older.reject(denied());
      },
      async () => {
        // The toast is the proof that the older handler ran.
        await microtasksUntil(() => toastsRaised().length > 0);
        expect(toastsRaised()).toEqual([`error: ${failedToast(DENIED)}`]);
      },
    ],
    [
      "success",
      (older) => {
        older.resolve({ status: "ok" });
      },
      // A success raises nothing to wait for.
      () => microtasksUntil(),
    ],
  ];
  it.each(OLDER_ANSWERS)(
    "does not let an older dialog's %s release a newer dialog's save",
    async (_, answerOlder, afterAnswer) => {
      const user = userEvent.setup();
      serve([TWO_DOMAINS]);
      renderTab(createAppQueryClient());
      await openCertificatesTab(user);

      const older = await saveHeld(user);
      await cancelDialog(user);
      const newer = heldOnce(putMock);
      await openEdit(user, 1);
      const save = screen.getByRole("button", { name: "Save" });
      fireEvent.click(save);
      await microtasksUntil(() => putMock.mock.calls.length === 2);
      expect(putMock).toHaveBeenCalledTimes(2);
      expect(sentBody(1).acmedomain1).toBe("domain=node2.example.com");

      // The older save is answered while the newer one is out, and nothing yet
      // has told the button so.
      answerOlder(older);
      await afterAnswer();

      // The premise again: still enabled, so this click reaches saveDomain.
      expect(save).toBeEnabled();
      fireEvent.click(save);
      await microtasksUntil();
      expect(putMock).toHaveBeenCalledTimes(2);

      newer.resolve({ status: "ok" });
      await flush();
    },
  );
});

// ── The node a dialog was opened for ────────────────────────────────────────

describe("a dialog whose node stops being the one shown", () => {
  const REFUSAL = `This dialog was opened for ${NODE}, which is no longer the node shown. Close it and try again.`;

  const OPENED: [name: string, open: (user: UserEvent) => Promise<void>][] = [
    ["an edit", (user) => openEdit(user, 1)],
    [
      "an add",
      async (user) => {
        await user.click(screen.getByRole("button", { name: /Add domain/ }));
        await user.type(
          screen.getByPlaceholderText("node1.example.com"),
          "node3.example.com",
        );
      },
    ],
  ];
  it.each(OPENED)(
    "refuses to send %s, and says why, while a dialog for the node it was opened for still saves",
    async (_, open) => {
      const user = userEvent.setup();
      const joins = serveNodeThatSortsFirst();
      const qc = createAppQueryClient();
      renderTab(qc);
      await openCertificatesTab(user);
      await open(user);
      await joins(qc);

      const dialog = screen.getByRole("dialog");
      // An add waits for the live config before it can be saved at all.
      await waitFor(() => {
        expect(
          within(dialog).getByRole("button", { name: "Save" }),
        ).toBeEnabled();
      });
      await user.click(within(dialog).getByRole("button", { name: "Save" }));

      expect(await within(dialog).findByText(REFUSAL)).toBeInTheDocument();
      await flush();
      expect(putMock).not.toHaveBeenCalled();
      expect(dialog).toHaveAttribute("data-state", "open");
      expectNoToast();

      // The control: a dialog opened for the node now shown goes to that node,
      // with that node's values and digest, so the refusal is not a block on saving.
      await cancelDialog(user);
      await openEdit(user, 0);
      await pressSave(user);
      await waitFor(() => {
        expect(putMock).toHaveBeenCalledTimes(1);
      });
      expect(putMock.mock.calls[0]?.[0]).toBe(CONFIG_PATH_0);
      expect(sentBody()).toEqual({
        acmedomain0: "domain=zero.example.com",
        digest: "d0",
      });
    },
  );
});

// ── The session ─────────────────────────────────────────────────────────────

// A save is made in a session, and a toast raised after that session ended is
// shown to whoever is signed in by then, with the node's name and the server's
// words in it: a sign-out, an expiry or another user signing in. So a save that
// settles after its session ended does nothing at all, and each place saveDomain
// would act is paired here with the same answer in a session that goes on. The
// page is dropped the way a sign-out drops it: the cache is cleared and the tab
// unmounted. (The three ways a session ends are api-client.session.test.ts's;
// one is used at each place.)
describe("a save that settles after its session ended", () => {
  beforeEach(() => {
    signInAsAdmin();
  });

  afterEach(() => {
    signOutForGood();
  });

  /** A session that goes on, or one of the ways it ends; `ended` says which. */
  const AFTER = (name: string): [string, () => void, boolean][] => [
    ["the session goes on", () => undefined, false],
    [name, row(SESSION_ENDS, name)[1], true],
  ];

  /** Waits until the one save has settled, as `status`, and then for whatever it queued. */
  async function saveSettled(qc: QueryClient, status: "success" | "error") {
    await waitFor(() => {
      expect(
        qc
          .getMutationCache()
          .getAll()
          .map((mutation) => mutation.state.status),
      ).toEqual([status]);
    });
    await flush();
  }

  it.each(AFTER("a sign-out"))(
    "%s: a failure that comes after the page was dropped is toasted, or not",
    async (_, end, ended) => {
      const user = userEvent.setup();
      serve([TWO_DOMAINS]);
      const qc = createAppQueryClient();
      renderTab(qc);
      await openCertificatesTab(user);

      const held = await saveHeld(user);
      end();
      await act(async () => {
        await qc.cancelQueries();
        qc.clear();
      });
      // The premise: the save is out and the cache no longer knows of it, so
      // what reports its failure is the promise saveDomain holds.
      expect(qc.getMutationCache().getAll()).toEqual([]);
      cleanup();
      held.reject(denied());

      if (ended) await expectSilence();
      else await expectOneToast(failedToast(DENIED));
      expect(putMock).toHaveBeenCalledTimes(1);
    },
  );

  it.each(AFTER("another user signing in"))(
    "%s: a stale digest is read again, or not",
    async (_, end, ended) => {
      const user = userEvent.setup();
      serve([TWO_DOMAINS, later("d2")]);
      const { qc } = renderTab(createAppQueryClient());
      await openCertificatesTab(user);

      const held = await saveHeld(user);
      const before = configGets().length;
      end();
      held.reject(conflict());

      if (ended) {
        await saveSettled(qc, "error");
        // A tab that is somehow still there: the session still wins, so there
        // is no read of the node as whoever is signed in now.
        expect(configGets()).toHaveLength(before);
      } else {
        await waitFor(() => {
          expect(configGets()).toHaveLength(before + 1);
        });
      }
      expectNoToast();
    },
  );

  it.each(AFTER("the same user signing in again"))(
    "%s: a save that succeeds closes the dialog, or not",
    async (_, end, ended) => {
      const user = userEvent.setup();
      serve([TWO_DOMAINS]);
      const { qc } = renderTab(createAppQueryClient());
      await openCertificatesTab(user);

      const held = await saveHeld(user);
      end();
      held.resolve({ status: "ok" });

      if (ended) {
        await saveSettled(qc, "success");
        expect(screen.getByRole("dialog")).toHaveAttribute(
          "data-state",
          "open",
        );
        expectNoToast();
      } else {
        await waitFor(() => {
          expect(screen.queryByRole("dialog")).toBeNull();
        });
      }
    },
  );

  // The guard that holds a dialog's Save shut while its save is out is released
  // whatever the session: a dialog that is somehow still there must not be left
  // unable to save.
  it.each([
    [
      "a failure",
      (held: ReturnType<typeof deferred<unknown>>) => {
        held.reject(denied());
      },
    ],
    [
      "a success",
      (held: ReturnType<typeof deferred<unknown>>) => {
        held.resolve({ status: "ok" });
      },
    ],
  ])(
    "does not hold Save shut once the session has ended and %s has come: the dialog can save again",
    async (_, answer) => {
      const user = userEvent.setup();
      serve([TWO_DOMAINS]);
      renderTab(createAppQueryClient());
      await openCertificatesTab(user);

      const held = await saveHeld(user);
      signOutForGood();
      answer(held);
      signInAsAdmin();
      // Once the tab has been told the save is over, which is when its button
      // reads "Save" again.
      await user.click(await screen.findByRole("button", { name: "Save" }));

      await waitFor(() => {
        expect(putMock).toHaveBeenCalledTimes(2);
      });
    },
  );

  describe("whose stale digest was read again", () => {
    /** An edit saved and refused as stale, with the read that follows held. */
    async function refusedWithReadHeld(user: UserEvent) {
      const read = deferred<NodeACMEConfig>();
      let call = 0;
      listMock.mockImplementation((path: string) =>
        path === NODES_PATH
          ? Promise.resolve([{ name: NODE, node_name: NODE }])
          : Promise.resolve([]),
      );
      getMock.mockImplementation((path: string) => {
        if (path !== CONFIG_PATH) return Promise.resolve(null);
        call += 1;
        return call === 1 ? Promise.resolve(TWO_DOMAINS) : read.promise;
      });
      putMock.mockRejectedValueOnce(conflict());
      renderTab(createAppQueryClient());
      await openCertificatesTab(user);
      await openEdit(user);
      await pressSave(user);
      // The read of the node that the refusal starts.
      await waitFor(() => {
        expect(configGets()).toHaveLength(2);
      });
      return () => {
        read.resolve(later("d2"));
      };
    }

    it.each(AFTER("a sign-out"))(
      "%s: the next save is pinned to what that read found, or to nothing it found",
      async (_, end, ended) => {
        const user = userEvent.setup();
        const answer = await refusedWithReadHeld(user);

        end();
        answer();
        await flush();
        await pressSave(user);

        await waitFor(() => {
          expect(putMock).toHaveBeenCalledTimes(2);
        });
        expect(sentBody(1).digest).toBe(ended ? "d1" : "d2");
      },
    );
  });
});

describe("ClusterACMETab Order Certificate and Renew", () => {
  const CERTS = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}/certificates`;

  // A custom certificate's key is chosen by the caller, so Upload also takes manage:cluster.
  it.each([
    [true, true],
    [false, false],
  ])("with manage:cluster %s, shows Upload: %s", async (cluster, shown) => {
    mockCanManageCluster = cluster;
    serve([{ digest: "d1" }]);
    renderTab();
    await openCertificatesTab(userEvent.setup());
    await screen.findByRole("button", { name: "Order certificate" });
    expect(!!screen.queryByRole("button", { name: "Upload" })).toBe(shown);
  });

  it.each([
    {
      button: "Order certificate",
      title: `Order a certificate for ${NODE}?`,
      mock: () => postMock,
      sends: [`${CERTS}/order`, {}],
    },
    {
      button: "Renew",
      title: `Renew the certificate of ${NODE} now?`,
      mock: () => putMock,
      sends: [`${CERTS}/renew`, { force: true }],
    },
  ])(
    "$button asks first and sends only on confirm",
    async ({ button, title, mock, sends }) => {
      const user = userEvent.setup();
      serve([TWO_DOMAINS]);
      postMock.mockResolvedValue({ upid: "UPID:pve-01:0:0:0:acmenewcert::" });
      renderTab();
      await openCertificatesTab(user);
      const opener = await screen.findByRole("button", { name: button });
      await waitFor(() => {
        expect(opener).toBeEnabled();
      });

      await user.click(opener);
      const dialog = await screen.findByRole("alertdialog");
      expect(
        within(dialog).getByRole("heading", { name: title }),
      ).toBeInTheDocument();
      expect(dialog).toHaveTextContent(
        "Nexara's live calls to the cluster fail until you verify the new certificate on the cluster's page",
      );
      expect(mock()).not.toHaveBeenCalled();

      // Both reload pveproxy, and Renew revokes the old certificate: red.
      const confirm = within(dialog).getByRole("button", { name: button });
      expect(confirm).toHaveClass("bg-destructive");
      await user.click(confirm);
      await waitFor(() => {
        expect(mock()).toHaveBeenCalledTimes(1);
      });
      expect(mock().mock.calls[0]).toEqual(sends);
    },
  );
});

describe("ClusterACMETab ACME domains from both sources", () => {
  const ACCOUNTS_PATH = `/api/v1/clusters/${CLUSTER}/acme/accounts`;
  /** serve(), with the cluster's ACME accounts listed too. */
  function serveWithAccounts(reads: NodeACMEConfig[], accounts: string[]) {
    serve(reads);
    listMock.mockImplementation((path: string) =>
      Promise.resolve(
        path === NODES_PATH
          ? [{ name: NODE, node_name: NODE }]
          : path === ACCOUNTS_PATH
            ? accounts.map((name) => ({ name }))
            : [],
      ),
    );
  }

  // Proxmox reads `acme`'s own domain list too (NodeConfig.pm get_acme_conf),
  // and orders for a node that has only that.
  it("lists a domain of `acme`'s list, and it enables Order", async () => {
    const user = userEvent.setup();
    serve([
      { acme: "account=default,domains=pve-01.example.com", digest: "d1" },
    ]);
    renderTab();
    await openCertificatesTab(user);

    const domain = await screen.findByRole("cell", {
      name: "pve-01.example.com",
    });
    expect(domain.closest("tr")).toHaveTextContent("HTTP");
    await waitFor(() => {
      expect(
        screen.getByRole("button", { name: "Order certificate" }),
      ).toBeEnabled();
    });
  });

  // A refusal as stale reads the node again, and the retry carries the new
  // read's digest instead of the one refused, which would be refused forever.
  const REMOVE = async (user: UserEvent) => {
    await user.click(
      await screen.findByRole("button", { name: "Remove x.example.com" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));
  };
  const USE_ACCOUNT = async (user: UserEvent) => {
    await user.click(
      within(screen.getByRole("dialog")).getByRole("button", {
        name: "Use account",
      }),
    );
  };
  it.each([
    ["a Remove", REMOVE, REMOVE, "account=a,domains=y.example.com"],
    [
      "an account change",
      async (user: UserEvent) => {
        await user.click(
          await screen.findByRole("button", { name: "Change account" }),
        );
        await user.click(
          within(await screen.findByRole("dialog")).getByRole("combobox"),
        );
        await user.click(await screen.findByRole("option", { name: "b" }));
        await USE_ACCOUNT(user);
      },
      USE_ACCOUNT,
      "account=b,domains=x.example.com;y.example.com",
    ],
  ])(
    "retries %s refused as stale with the digest read after it",
    async (_, start, retry, acme) => {
      const user = userEvent.setup();
      const read = {
        acme: "account=a,domains=x.example.com;y.example.com",
        digest: "d1",
      };
      serveWithAccounts([read, { ...read, digest: "d2" }], ["a", "b"]);
      putMock.mockRejectedValueOnce(conflict());
      renderTab();
      await openCertificatesTab(user);

      await start(user);
      await waitFor(() => {
        expect(configGets()).toHaveLength(2);
      });
      await flush();
      await retry(user);

      await waitFor(() => {
        expect(putMock).toHaveBeenCalledTimes(2);
      });
      expect(sentBody(1)).toEqual({ acme, digest: "d2" });
    },
  );

  // Each rewrite of `acme` keeps the rest of it and carries the digest of the
  // read it was based on (node-acme.ts holds the rules).
  it("Remove asks first, then cuts the domain from `acme`, with the read's digest", async () => {
    const user = userEvent.setup();
    serve([
      { acme: "account=a,domains=x.example.com;y.example.com", digest: "d1" },
    ]);
    renderTab();
    await openCertificatesTab(user);

    await user.click(
      await screen.findByRole("button", { name: "Remove x.example.com" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(putMock).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(putMock.mock.calls[0]).toEqual([
      CONFIG_PATH,
      { acme: "account=a,domains=y.example.com", digest: "d1" },
    ]);
  });

  it("Change account rewrites the account and keeps the domains", async () => {
    const user = userEvent.setup();
    serveWithAccounts(
      [{ acme: "account=a,domains=x.example.com", digest: "d1" }],
      ["a", "b"],
    );
    renderTab();
    await openCertificatesTab(user);

    await user.click(
      await screen.findByRole("button", { name: "Change account" }),
    );
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("combobox"));
    await user.click(await screen.findByRole("option", { name: "b" }));
    await user.click(
      within(dialog).getByRole("button", { name: "Use account" }),
    );

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledTimes(1);
    });
    expect(putMock.mock.calls[0]).toEqual([
      CONFIG_PATH,
      { acme: "account=b,domains=x.example.com", digest: "d1" },
    ]);
  });
});

describe("ClusterACMETab Order over an installed certificate", () => {
  const CERTS = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}/certificates`;
  const ACCOUNTS = `/api/v1/clusters/${CLUSTER}/acme/accounts`;
  /** serve(), with the node's certificates and the cluster's accounts listed. */
  function serveCerts(
    read: NodeACMEConfig,
    certs: string[],
    accounts: string[],
  ) {
    serve([read]);
    listMock.mockImplementation((path: string) =>
      Promise.resolve(
        path === NODES_PATH
          ? [{ name: NODE, node_name: NODE }]
          : path === CERTS
            ? certs.map((filename) => ({ filename }))
            : path === ACCOUNTS
              ? accounts.map((name) => ({ name }))
              : [],
      ),
    );
    postMock.mockResolvedValue({ upid: "UPID:pve-01:0:0:0:acmenewcert::" });
  }

  async function confirmOrder(user: UserEvent, shown: string) {
    renderTab();
    await openCertificatesTab(user);
    await screen.findByText(shown);
    // The accounts are in once Change account is offered.
    await screen.findByRole("button", { name: "Change account" });
    const opener = screen.getByRole("button", { name: "Order certificate" });
    await waitFor(() => {
      expect(opener).toBeEnabled();
    });
    await user.click(opener);
    return screen.findByRole("alertdialog");
  }

  // Until the certificates are read nobody knows whether the order needs force.
  it.each([
    [
      "still being read",
      () => new Promise(() => undefined),
      "Reading the node's certificates…",
    ],
    [
      "unreadable",
      () => Promise.reject(denied()),
      "The node's certificates could not be read",
    ],
  ])(
    "holds Order shut while the certificates are %s",
    async (_, certs, title) => {
      const user = userEvent.setup();
      serveCerts(TWO_DOMAINS, [], ["default"]);
      const list = listMock.getMockImplementation();
      listMock.mockImplementation((path: string) =>
        path === CERTS ? certs() : (list?.(path) as unknown),
      );
      renderTab();
      await openCertificatesTab(user);

      const order = await screen.findByRole("button", {
        name: "Order certificate",
      });
      await waitFor(() => {
        expect(order).toHaveAttribute("title", title);
      });
      expect(order).toBeDisabled();
    },
  );

  // Proxmox refuses an order without force while pveproxy-ssl.pem exists
  // (API2/ACME.pm), which every order before also leaves.
  it.each([
    [
      "a node serving a certificate of its own",
      "pveproxy-ssl.pem",
      { force: true },
      true,
    ],
    ["a node on its self-signed one", "pve-ssl.pem", {}, false],
  ])("%s", async (_, file, body, replaces) => {
    const user = userEvent.setup();
    serveCerts(TWO_DOMAINS, ["pve-root-ca.pem", file], ["default"]);
    const dialog = await confirmOrder(user, file);

    expect(
      dialog.textContent.includes(
        `This replaces the certificate installed on ${NODE}.`,
      ),
    ).toBe(replaces);
    await user.click(
      within(dialog).getByRole("button", { name: "Order certificate" }),
    );
    await waitFor(() => {
      expect(postMock).toHaveBeenCalledTimes(1);
    });
    expect(postMock.mock.calls[0]).toEqual([`${CERTS}/order`, body]);
  });

  // Proxmox's own view orders only with an account the cluster has; Nexara
  // warns and leaves the choice to the operator.
  it("warns when the node's account is not among the cluster's", async () => {
    const user = userEvent.setup();
    serveCerts(
      { ...TWO_DOMAINS, acme: "account=acct02" },
      ["pve-ssl.pem"],
      ["acct01"],
    );
    const dialog = await confirmOrder(user, "pve-ssl.pem");

    expect(dialog).toHaveTextContent(
      `This cluster has no ACME account acct02, which ${NODE} orders with, so Proxmox would fail the order.`,
    );
  });
});

describe("ClusterACMETab plugins", () => {
  async function rowOf(name: string): Promise<HTMLElement> {
    const tr = (await screen.findByText(name)).closest("tr");
    if (!tr) throw new Error(`no table row holds ${name}`);
    return tr;
  }

  // The list's delay, disable and nodes (ACMEPlugin.pm index); never a Data column.
  it("shows each plugin's validation delay, a disabled mark and its nodes", async () => {
    const user = userEvent.setup();
    const PLUGINS = `/api/v1/clusters/${CLUSTER}/acme/plugins`;
    listMock.mockImplementation((path: string) =>
      Promise.resolve(
        path === PLUGINS
          ? [
              {
                plugin: "plugin01",
                type: "dns",
                api: "cf",
                "validation-delay": 60,
                disable: true,
                nodes: "pve-01,pve-02",
              },
              { plugin: "plugin02", type: "standalone" },
            ]
          : [],
      ),
    );
    getMock.mockResolvedValue(null);
    renderTab();

    await user.click(screen.getByRole("button", { name: "Plugins" }));
    expect(
      within(await rowOf("plugin01")).getByText("60 s"),
    ).toBeInTheDocument();
    expect(
      within(await rowOf("plugin01")).getByText("Disabled"),
    ).toBeInTheDocument();
    expect(
      within(await rowOf("plugin01")).getByText("pve-01,pve-02"),
    ).toBeInTheDocument();
    expect(
      within(await rowOf("plugin02")).getByText("Default (30 s)"),
    ).toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "Data" })).toBeNull();
  });

  // The edit sends the changed key and the save token it was read with, and never
  // credentials it was not given.
  it("Edit sends a delay change with the read's token and no data", async () => {
    const user = userEvent.setup();
    const PLUGINS = `/api/v1/clusters/${CLUSTER}/acme/plugins`;
    listMock.mockImplementation((path: string) =>
      Promise.resolve(
        path === PLUGINS
          ? [{ plugin: "plugin01", type: "dns", api: "cf" }]
          : [],
      ),
    );
    getMock.mockImplementation((path: string) =>
      Promise.resolve(
        path === `${PLUGINS}/plugin01`
          ? {
              plugin: "plugin01",
              type: "dns",
              api: "cf",
              has_data: true,
              digest: "v1.token",
            }
          : null,
      ),
    );
    putMock.mockResolvedValue({ status: "ok" });
    renderTab();

    await user.click(screen.getByRole("button", { name: "Plugins" }));
    await user.click(
      await screen.findByRole("button", { name: "Edit plugin plugin01" }),
    );
    const delay = await screen.findByLabelText("Validation delay (seconds)");
    await user.type(delay, "60");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(putMock).toHaveBeenCalledWith(`${PLUGINS}/plugin01`, {
        "validation-delay": 60,
        digest: "v1.token",
      });
    });
  });
});

describe("ClusterACMETab certificate details and accounts", () => {
  const CERTS = `/api/v1/clusters/${CLUSTER}/nodes/${NODE}/certificates`;
  const ACCOUNTS = `/api/v1/clusters/${CLUSTER}/acme/accounts`;
  const PEM = "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n";
  const FINGERPRINT = "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99";
  /** serve(), the node's certificates and the cluster's accounts listed too. */
  function serveLists(lists: Record<string, unknown[]>) {
    serve([TWO_DOMAINS]);
    listMock.mockImplementation((path: string) =>
      Promise.resolve(
        path === NODES_PATH
          ? [{ name: NODE, node_name: NODE }]
          : (lists[path] ?? []),
      ),
    );
  }

  // Proxmox's View Certificate (node/Certificates.js): its fields and the PEM.
  it("View certificate shows the fingerprint and the PEM", async () => {
    const user = userEvent.setup();
    serveLists({
      [CERTS]: [
        {
          filename: "pveproxy-ssl.pem",
          fingerprint: FINGERPRINT,
          "public-key-type": "rsaEncryption",
          "public-key-bits": 2048,
          pem: PEM,
        },
      ],
    });
    renderTab();

    await user.click(
      await screen.findByRole("button", { name: "View certificate" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Certificate pveproxy-ssl.pem",
    });
    expect(within(dialog).getByText(FINGERPRINT)).toBeInTheDocument();
    expect(within(dialog).getByText("2048")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Raw Certificate")).toHaveValue(PEM);
  });

  // Proxmox's account list carries names only, and its own table shows that
  // (ACMEAccount.pm index, panel/ACMEAccount.js).
  it("lists the accounts by name alone", async () => {
    const user = userEvent.setup();
    serveLists({ [ACCOUNTS]: [{ name: "default" }] });
    renderTab();

    await user.click(screen.getByRole("button", { name: "Accounts" }));
    const table = await screen.findByRole("table");
    expect(within(table).getByText("default")).toBeInTheDocument();
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual(["Name"]);
  });
});
