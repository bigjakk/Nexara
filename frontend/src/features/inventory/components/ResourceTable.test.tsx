import { useRef } from "react";
import { describe, it, expect, beforeEach, afterEach } from "vitest";
import { GUEST_ACTION_PERMISSIONS, grantPermissions } from "@/test/permissions";
import { fireEvent, screen, within, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { ResourceTable } from "./ResourceTable";
import type { InventoryRow } from "../types/inventory";
import { useVMContextMenuStore } from "@/stores/vm-context-menu-store";

// Mock localStorage
const localStorageMock = (() => {
  let store = new Map<string, string>();
  return {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => {
      store.set(key, value);
    },
    removeItem: (key: string) => {
      store.delete(key);
    },
    clear: () => {
      store = new Map();
    },
  };
})();
Object.defineProperty(window, "localStorage", { value: localStorageMock });

function makeRow(
  overrides: Partial<InventoryRow> & { key: string },
): InventoryRow {
  return {
    id: "id-1",
    type: "vm",
    name: "test-vm",
    status: "running",
    clusterName: "Cluster1",
    clusterId: "c1",
    nodeName: "node1",
    vmid: 100,
    cpuCount: 4,
    memTotal: 8589934592,
    diskTotal: 107374182400,
    uptime: 86400,
    tags: "",
    haState: "",
    pool: "",
    template: false,
    ostype: "",
    configOstype: "",
    cpuPercent: 50,
    memPercent: 60,
    diskReadBps: null,
    diskWriteBps: null,
    netInBps: null,
    netOutBps: null,
    ...overrides,
  };
}

function generateRows(count: number): InventoryRow[] {
  return Array.from({ length: count }, (_, i) =>
    makeRow({
      key: `c1:vm:${String(i)}`,
      id: `vm-${String(i)}`,
      name: `vm-${String(i).padStart(4, "0")}`,
      vmid: 100 + i,
      cpuPercent: Math.round((i / count) * 100),
      memPercent: Math.round(((count - i) / count) * 100),
    }),
  );
}

beforeEach(() => {
  grantPermissions(...GUEST_ACTION_PERMISSIONS);
});

describe("ResourceTable", () => {
  beforeEach(() => {
    localStorageMock.clear();
  });

  // Both offered every action whatever the role, and the server refused it.
  it("offers a user without the permissions no guest action, in the row menu or the bulk toolbar", async () => {
    grantPermissions("view:vm");
    const user = userEvent.setup();
    renderWithProviders(<ResourceTable data={[makeRow({ key: "c1:vm:0" })]} />);
    await user.click(screen.getByRole("checkbox", { name: "Select row" }));
    const bulk = screen.getByRole("group", { name: "Bulk actions" });
    expect(
      within(bulk)
        .getAllByRole("button")
        .map((b) => b.textContent),
    ).toEqual(["Clear"]);
    await user.click(
      screen.getByRole("button", { name: "Actions for test-vm" }),
    );
    for (const name of ["Shutdown", "Clone", "Migrate", "Destroy"]) {
      expect(screen.queryByRole("button", { name })).toBeNull();
    }
  });

  it("renders empty state when no data", () => {
    renderWithProviders(<ResourceTable data={[]} />);
    expect(screen.getByText("No resources found.")).toBeInTheDocument();
  });

  it("renders rows with name and status", () => {
    const data = [
      makeRow({ key: "c1:vm:1", name: "web-01", status: "running" }),
      makeRow({ key: "c1:vm:2", name: "db-01", status: "stopped" }),
    ];
    renderWithProviders(<ResourceTable data={data} />);
    const running = screen.getByText("web-01").closest("tr");
    const stopped = screen.getByText("db-01").closest("tr");
    if (running === null || stopped === null) throw new Error("no row");
    // A running guest is the dot alone; any other state is also spelled out.
    expect(
      within(running).getByRole("img", { name: "Running" }),
    ).toBeInTheDocument();
    expect(within(running).queryByText("Running")).not.toBeInTheDocument();
    expect(within(stopped).getByText("Stopped")).toBeInTheDocument();
  });

  it("spells out a halted VM's QEMU state in place of Running", () => {
    renderWithProviders(
      <ResourceTable
        data={[
          makeRow({ key: "c1:vm:1", name: "web-01", runState: "io-error" }),
        ]}
      />,
    );
    const halted = screen.getByText("web-01").closest("tr");
    if (halted === null) throw new Error("no row");
    expect(
      within(halted).getByRole("img", { name: "I/O error" }),
    ).toBeInTheDocument();
    expect(within(halted).getByText("I/O error")).toBeInTheDocument();
  });

  it("narrows to one power state with the quick filter", async () => {
    const user = userEvent.setup();
    const data = [
      makeRow({ key: "c1:vm:1", name: "web-01", status: "running" }),
      makeRow({ key: "c1:vm:2", name: "db-01", status: "stopped" }),
    ];
    renderWithProviders(<ResourceTable data={data} />);

    await user.click(screen.getByRole("button", { name: /Stopped/ }));

    expect(screen.getByText("db-01")).toBeInTheDocument();
    expect(screen.queryByText("web-01")).not.toBeInTheDocument();
    expect(screen.getByText("1 resource total (2 unfiltered)")).toBeVisible();
    // The segment is the search's Status chip, and the chip is the segment.
    await user.click(
      screen.getByRole("button", { name: "Remove filter: Status is Stopped" }),
    );
    expect(screen.getByRole("button", { name: /^All/ })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
  });

  // A row ticked under one filter can leave it (stopped while only running
  // guests were listed); it must not come back ticked into a bulk action.
  it("drops the selection when the quick filter changes", async () => {
    const user = userEvent.setup();
    const web = makeRow({ key: "c1:vm:1", name: "web-01", status: "running" });
    const db = makeRow({ key: "c1:vm:2", name: "db-01", status: "stopped" });
    const view = renderWithProviders(<ResourceTable data={[web, db]} />);
    await user.click(screen.getByRole("button", { name: /Running/ }));
    await user.click(screen.getByRole("checkbox", { name: "Select row" }));
    expect(screen.getByText("1 selected")).toBeInTheDocument();

    view.rerender(<ResourceTable data={[{ ...web, status: "stopped" }, db]} />);
    await user.click(screen.getByRole("button", { name: /^All/ }));

    expect(screen.queryByText(/selected/)).not.toBeInTheDocument();
    for (const box of screen.getAllByRole("checkbox", { name: "Select row" })) {
      expect(box).not.toBeChecked();
    }
  });

  // The toolbar's Shutdown is Proxmox's noun; the question and its button
  // need the verb.
  it("asks before a bulk shutdown in the verb's words", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <ResourceTable data={[makeRow({ key: "c1:vm:1", name: "web-01" })]} />,
    );
    await user.click(screen.getByRole("checkbox", { name: "Select row" }));
    await user.click(screen.getByRole("button", { name: "Shutdown" }));
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByText(/^This will shut down 1 resource\./),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByRole("button", { name: "Shut down 1 resource" }),
    ).toBeInTheDocument();
  });

  // The same through the search, by a row leaving it while the search stays.
  it("unticks a row that leaves the search's view", async () => {
    const user = userEvent.setup();
    const web = makeRow({ key: "c1:vm:1", name: "web-01", status: "running" });
    const db = makeRow({ key: "c1:vm:2", name: "db-01", status: "stopped" });
    const view = renderWithProviders(<ResourceTable data={[web, db]} />);
    const search = screen.getByPlaceholderText(/Search/);
    await user.type(search, "status:running{Enter}");
    await user.click(screen.getByRole("checkbox", { name: "Select row" }));
    expect(screen.getByText("1 selected")).toBeInTheDocument();

    view.rerender(<ResourceTable data={[{ ...web, status: "stopped" }, db]} />);
    await user.click(screen.getByRole("button", { name: "Clear the search" }));

    expect(screen.queryByText(/selected/)).not.toBeInTheDocument();
    for (const box of screen.getAllByRole("checkbox", { name: "Select row" })) {
      expect(box).not.toBeChecked();
    }
  });

  // Right-click is not the only way to the row menu on a desktop.
  it("opens the row menu from the row's Actions button on a desktop", async () => {
    const user = userEvent.setup();
    renderWithProviders(<ResourceTable data={[makeRow({ key: "c1:vm:0" })]} />);

    await user.click(
      screen.getByRole("button", { name: "Actions for test-vm" }),
    );

    expect(screen.getByRole("button", { name: "Clone" })).toBeInTheDocument();
    expect(
      screen.getByRole("checkbox", { name: "Select row" }),
    ).not.toBeChecked();
  });

  it("shows correct resource count", () => {
    const data = generateRows(50);
    renderWithProviders(<ResourceTable data={data} />);
    expect(screen.getByText("50 resources total")).toBeInTheDocument();
  });

  it("paginates with default page size of 25", () => {
    const data = generateRows(50);
    renderWithProviders(<ResourceTable data={data} />);
    expect(screen.getByText("Page 1 of 2")).toBeInTheDocument();
  });

  it("navigates to next page", async () => {
    const user = userEvent.setup();
    const data = generateRows(50);
    renderWithProviders(<ResourceTable data={data} />);

    await user.click(screen.getByRole("button", { name: "Next page" }));

    expect(screen.getByText("Page 2 of 2")).toBeInTheDocument();
  });

  it("renders 1000+ rows without error", () => {
    const data = generateRows(1000);
    renderWithProviders(<ResourceTable data={data} />);
    expect(screen.getByText("1000 resources total")).toBeInTheDocument();
    expect(screen.getByText("Page 1 of 40")).toBeInTheDocument();
  });

  it("filters rows via search", async () => {
    const user = userEvent.setup();
    const data = [
      makeRow({ key: "c1:vm:1", name: "web-server", type: "vm" }),
      makeRow({ key: "c1:ct:1", name: "dns-container", type: "ct" }),
      makeRow({ key: "c1:node:1", name: "node1", type: "node", vmid: null }),
    ];
    renderWithProviders(<ResourceTable data={data} />);

    const searchInput = screen.getByPlaceholderText(/Search/);
    await user.type(searchInput, "type:vm{Enter}");

    // After typing, only VM should be shown (text includes unfiltered count)
    await waitFor(() => {
      expect(screen.getByText(/1 resource total/)).toBeInTheDocument();
    });
  });

  // A node's VMID is blank; as null it sorted ahead of every guest ascending.
  it("keeps blank VMIDs last when sorting ascending", async () => {
    const user = userEvent.setup();
    const data = [
      makeRow({ key: "c1:node:1", type: "node", name: "pve-01", vmid: null }),
      makeRow({ key: "c1:vm:2", name: "linux02", vmid: 102 }),
      makeRow({ key: "c1:vm:1", name: "linux01", vmid: 101 }),
    ];
    renderWithProviders(<ResourceTable data={data} />);
    await user.click(screen.getByRole("button", { name: /VMID/ }));
    const names = screen
      .getAllByRole("row")
      .slice(1)
      .map((r) => (/linux0\d|pve-01/.exec(r.textContent) ?? [""])[0]);
    expect(names).toEqual(["linux01", "linux02", "pve-01"]);
  });

  // Left to pick a sort, the table goes by the first ten rows: none of these
  // ten has a digit, which put linux10 before linux2.
  it("sorts names in natural order", async () => {
    const user = userEvent.setup();
    const plain = "j i h g f e d c b a".split(" ").map((c) => `guest-${c}`);
    const data = [...plain, "linux10", "linux2"].map((name) =>
      makeRow({ key: name, name }),
    );
    renderWithProviders(<ResourceTable data={data} />);

    await user.click(screen.getByRole("button", { name: /Name/ }));

    const names = screen
      .getAllByRole("row")
      .slice(1)
      .map((r) => (/guest-[a-j]|linux\d+/.exec(r.textContent) ?? [""])[0]);
    expect(names).toEqual([...plain.reverse(), "linux2", "linux10"]);
  });
});

// A dialog one of the row menu's items opens takes what had focus as the
// element to return to — and the menu's own buttons go with the menu.
describe("ResourceTable — the row menu gives focus back", () => {
  const desktop = window.matchMedia.bind(window);
  beforeEach(() => {
    localStorageMock.clear();
    // Below the mobile line, where each row has an Actions button.
    window.matchMedia = (query: string) =>
      Object.assign(desktop(query), { matches: true });
  });
  afterEach(() => {
    window.matchMedia = desktop;
    useVMContextMenuStore.getState().closeDialog();
  });

  // A second click closed the menu as an outside press, and its click opened
  // it again.
  it("closes on a second click of the Actions button, which says whether it is open", async () => {
    const user = userEvent.setup();
    renderWithProviders(<ResourceTable data={[makeRow({ key: "c1:vm:0" })]} />);
    const actions = screen.getByRole("button", { name: "Actions for test-vm" });
    expect(actions).toHaveAttribute("aria-expanded", "false");

    await user.click(actions);
    expect(screen.getByRole("button", { name: "Clone" })).toBeInTheDocument();
    expect(actions).toHaveAttribute("aria-expanded", "true");

    await user.click(actions);
    expect(screen.queryByRole("button", { name: "Clone" })).toBeNull();
    expect(actions).toHaveAttribute("aria-expanded", "false");
  });

  it("closes on a click of the Actions button of a row opened by a right click", async () => {
    const user = userEvent.setup();
    renderWithProviders(<ResourceTable data={[makeRow({ key: "c1:vm:0" })]} />);
    fireEvent.contextMenu(screen.getByRole("link", { name: "test-vm" }));
    const actions = screen.getByRole("button", { name: "Actions for test-vm" });
    expect(actions).toHaveAttribute("aria-expanded", "true");

    await user.click(actions);
    expect(screen.queryByRole("button", { name: "Clone" })).toBeNull();
    expect(actions).toHaveAttribute("aria-expanded", "false");
  });

  // Released off the button, that press clicks nothing: it closes the menu as
  // any other outside press does.
  it("closes on a press of the open row's Actions button released off it", async () => {
    const user = userEvent.setup();
    renderWithProviders(<ResourceTable data={[makeRow({ key: "c1:vm:0" })]} />);
    const actions = screen.getByRole("button", { name: "Actions for test-vm" });
    await user.click(actions);

    await user.pointer([
      { keys: "[MouseLeft>]", target: actions },
      { target: document.body },
      { keys: "[/MouseLeft]" },
    ]);
    expect(screen.queryByRole("button", { name: "Clone" })).toBeNull();
    expect(actions).toHaveAttribute("aria-expanded", "false");
  });

  // A refresh or a filter can take the row away: its menu goes with it.
  it("closes when its row leaves the table", async () => {
    const user = userEvent.setup();
    const rows = [
      makeRow({ key: "c1:vm:0" }),
      makeRow({ key: "c1:vm:1", id: "id-2", name: "test-vm-2", vmid: 101 }),
    ];
    const view = renderWithProviders(<ResourceTable data={rows} />);
    await user.click(
      screen.getByRole("button", { name: "Actions for test-vm" }),
    );
    expect(screen.getByRole("button", { name: "Clone" })).toBeInTheDocument();

    view.rerender(<ResourceTable data={rows.slice(1)} />);
    expect(screen.queryByRole("button", { name: "Clone" })).toBeNull();
  });

  it("to the row's Actions button when one of its items is chosen", async () => {
    const user = userEvent.setup();
    renderWithProviders(<ResourceTable data={[makeRow({ key: "c1:vm:0" })]} />);
    const actions = screen.getByRole("button", { name: "Actions for test-vm" });
    await user.click(actions);

    await user.click(screen.getByRole("button", { name: "Clone" }));

    expect(useVMContextMenuStore.getState().openDialog).toBe("clone");
    expect(document.activeElement).toBe(actions);
  });

  it("to what a right click on the row landed on", async () => {
    window.matchMedia = desktop;
    const user = userEvent.setup();
    renderWithProviders(<ResourceTable data={[makeRow({ key: "c1:vm:0" })]} />);
    const name = screen.getByRole("link", { name: "test-vm" });
    fireEvent.contextMenu(name);

    await user.click(screen.getByRole("button", { name: "Clone" }));

    expect(useVMContextMenuStore.getState().openDialog).toBe("clone");
    expect(document.activeElement).toBe(name);
  });

  it("to the row's first control when a right click landed on none", async () => {
    window.matchMedia = desktop;
    const user = userEvent.setup();
    renderWithProviders(<ResourceTable data={[makeRow({ key: "c1:vm:0" })]} />);
    const cluster = screen.getByText("Cluster1");
    const row = cluster.closest("tr");
    if (row === null) throw new Error("no row");
    fireEvent.contextMenu(cluster);

    await user.click(screen.getByRole("button", { name: "Clone" }));

    expect(document.activeElement).toBe(
      within(row).getByRole("checkbox", { name: "Select row" }),
    );
  });

  it("on Escape", async () => {
    window.matchMedia = desktop;
    const user = userEvent.setup();
    renderWithProviders(<ResourceTable data={[makeRow({ key: "c1:vm:0" })]} />);
    const name = screen.getByRole("link", { name: "test-vm" });
    fireEvent.contextMenu(name);

    await user.keyboard("{Escape}");

    expect(
      screen.queryByRole("button", { name: "Clone" }),
    ).not.toBeInTheDocument();
    expect(document.activeElement).toBe(name);
  });

  // A terminal as xterm is one: a mousedown on it focuses its own input and
  // cancels the browser's focusing of what was clicked.
  function Terminal() {
    const input = useRef<HTMLTextAreaElement>(null);
    return (
      <div
        data-testid="terminal"
        onMouseDown={(e) => {
          e.preventDefault();
          input.current?.focus();
        }}
      >
        <textarea ref={input} aria-label="Terminal input" />
      </div>
    );
  }

  it("not after a click outside, which leaves focus where it put it", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <>
        <ResourceTable data={[makeRow({ key: "c1:vm:0" })]} />
        <Terminal />
      </>,
    );
    await user.click(
      screen.getByRole("button", { name: "Actions for test-vm" }),
    );

    await user.click(screen.getByTestId("terminal"));

    expect(
      screen.queryByRole("button", { name: "Clone" }),
    ).not.toBeInTheDocument();
    expect(document.activeElement).toBe(
      screen.getByRole("textbox", { name: "Terminal input" }),
    );
  });
});
