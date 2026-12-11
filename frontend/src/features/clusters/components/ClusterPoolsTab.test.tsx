import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { ClusterPoolsTab } from "./ClusterPoolsTab";
import { unaddressableHint } from "@/lib/api-path";
import {
  createTestQueryClient,
  expectOnScreen,
  renderWithProviders,
} from "@/test/test-utils";

const CLUSTER = "cccccccc-0000-0000-0000-000000000003";
const POOLS_PATH = `/api/v1/clusters/${CLUSTER}/pools`;
const POOL_PATH = `/api/v1/clusters/${CLUSTER}/pool`;

const listMock = vi.fn();
const getMock = vi.fn();
const deleteMock = vi.fn();
const putMock = vi.fn();

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock({
    list: (path: string) => listMock(path) as unknown,
    get: (path: string) => getMock(path) as unknown,
    delete: (...args: unknown[]) => deleteMock(...args) as unknown,
    put: (...args: unknown[]) => putMock(...args) as unknown,
  }),
);

vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true, canView: () => false }),
}));

function renderTab() {
  return renderWithProviders(<ClusterPoolsTab clusterId={CLUSTER} />, {
    client: createTestQueryClient({ keepCache: true }),
    router: false,
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  // Two pools: an ordinary one, and one named ".." — a name Proxmox's pool
  // id format admits and a browser cannot put in a path.
  listMock.mockImplementation((path: string) =>
    Promise.resolve(
      path === POOLS_PATH
        ? [
            { poolid: "pool01", comment: "web tier" },
            { poolid: "..", comment: "made outside Nexara" },
          ]
        : [],
    ),
  );
  getMock.mockResolvedValue({ poolid: "pool01", members: [] });
  deleteMock.mockResolvedValue(undefined);
});

describe("deleting a pool", () => {
  it("asks first, names the pool, and sends nothing on Cancel", async () => {
    const user = userEvent.setup();
    renderTab();

    await user.click(
      await screen.findByRole("button", { name: "Delete pool01" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(
      within(dialog).getByRole("heading", { name: "Delete pool pool01?" }),
    ).toBeInTheDocument();
    // What Proxmox's delete_pool does to a pool with members: it refuses.
    expect(dialog).toHaveTextContent(
      "Proxmox refuses to delete a pool that still has members",
    );

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(deleteMock).not.toHaveBeenCalled();
  });

  it("sends exactly one DELETE, naming that pool, on Confirm", async () => {
    const user = userEvent.setup();
    renderTab();

    await user.click(
      await screen.findByRole("button", { name: "Delete pool01" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    // Before the confirmation nothing has been sent — the button only asks.
    expect(deleteMock).not.toHaveBeenCalled();
    await user.click(
      within(dialog).getByRole("button", { name: "Delete pool" }),
    );

    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(deleteMock.mock.calls).toEqual([[`${POOL_PATH}?pool_id=pool01`]]);
  });
});

/** The table row a piece of visible text sits in. */
function rowOf(text: string): HTMLElement {
  const row = screen.getByText(text).closest("tr");
  if (!(row instanceof HTMLElement)) throw new Error(`${text} is not in a row`);
  return row;
}

describe("a pool Nexara cannot address", () => {
  it("keeps its row, and shows why as text in place of its actions", async () => {
    renderTab();

    await screen.findByText("made outside Nexara");
    const row = rowOf("made outside Nexara");
    // The reason, as text in the row — a disabled button's title never shows
    // (Button takes no pointer events or focus when disabled) — and no
    // action to try. On screen as far as jsdom can tell: see expectOnScreen.
    expectOnScreen(within(row).getByText(reasonFor("..")));
    expect(within(row).queryAllByRole("button")).toEqual([]);
    // The ordinary pool's actions are live: nothing here hides every row's.
    const ordinary = rowOf("web tier");
    expect(
      within(ordinary).getByRole("button", { name: "Delete pool01" }),
    ).toBeEnabled();
    expect(
      within(ordinary).getByRole("button", { name: "Edit pool01" }),
    ).toBeEnabled();
  });

  it("explains itself when expanded, and never asks the server about it", async () => {
    const user = userEvent.setup();
    renderTab();

    await user.click(await screen.findByText("made outside Nexara"));
    // Once in its row, once more where its members would be.
    await waitFor(() => {
      expect(screen.getAllByText(reasonFor(".."))).toHaveLength(2);
    });

    // Positive control: expanding the ordinary pool DOES read it, so the
    // absence of a read for ".." is not just an absence of reads.
    await user.click(screen.getByText("web tier"));
    await waitFor(() => {
      expect(getMock).toHaveBeenCalled();
    });
    expect(getMock.mock.calls).toEqual([[`${POOL_PATH}?pool_id=pool01`]]);
    expect(deleteMock).not.toHaveBeenCalled();
  });
});

describe("a nested pool", () => {
  // The id travels as pool_id, so "infra/prod" is read, edited and deleted like any other.
  it("is edited through PUT .../pool with its id in the body, and has no History", async () => {
    listMock.mockResolvedValue([{ poolid: "infra/prod", comment: "nested" }]);
    getMock.mockResolvedValue({ poolid: "infra/prod", comment: "nested" });
    putMock.mockResolvedValue(undefined);
    const user = userEvent.setup();
    renderTab();

    await screen.findByText("nested");
    const row = rowOf("nested");
    expect(within(row).queryByRole("button", { name: /history/i })).toBeNull();
    await user.click(
      within(row).getByRole("button", { name: "Edit infra/prod" }),
    );
    const dialog = await screen.findByRole("dialog");
    const input = await within(dialog).findByDisplayValue("nested");
    await user.clear(input);
    await user.type(input, "renamed");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(putMock).toHaveBeenCalled();
    });
    expect(getMock).toHaveBeenCalledWith(`${POOL_PATH}?pool_id=infra%2Fprod`);
    expect(putMock.mock.calls).toEqual([
      [POOL_PATH, { pool_id: "infra/prod", comment: "renamed" }],
    ]);
  });
});

describe("the Add VM dialog's move hint", () => {
  // The server sends allow-move from 8.1 on; below it (or unknown) a guest in another pool is refused.
  it.each([
    ["8.2", true],
    ["8.0", false],
    ["", false],
  ])("on a %s cluster shows it: %s", async (pveVersion, shown) => {
    getMock.mockImplementation((path: string) =>
      Promise.resolve(
        path === `/api/v1/clusters/${CLUSTER}`
          ? { id: CLUSTER, pve_version: pveVersion }
          : { poolid: "pool01", members: [] },
      ),
    );
    const user = userEvent.setup();
    renderTab();
    await user.click(await screen.findByText("web tier"));
    await user.click(await screen.findByRole("button", { name: "Add VM" }));
    const dialog = await screen.findByRole("dialog");
    await waitFor(() => {
      expect(getMock).toHaveBeenCalledWith(`/api/v1/clusters/${CLUSTER}`);
    });
    await waitFor(() => {
      expect(
        within(dialog).queryByText(/will be removed from it first/) !== null,
      ).toBe(shown);
    });
  });
});

function reasonFor(name: string): string {
  const reason = unaddressableHint(name);
  if (reason === null) throw new Error(`${name} is addressable`);
  return reason;
}

describe("editing a pool", () => {
  it("offers no Save when the pool could not be read, so no PUT can blank its comment", async () => {
    getMock.mockRejectedValue(new Error("boom"));
    const user = userEvent.setup();
    renderTab();

    await user.click(
      await screen.findByRole("button", { name: "Edit pool01" }),
    );

    const dialog = await screen.findByRole("dialog");
    expect(
      await within(dialog).findByRole("button", { name: "Retry" }),
    ).toBeInTheDocument();
    expect(
      within(dialog).queryByRole("button", { name: "Save" }),
    ).not.toBeInTheDocument();
  });
});
