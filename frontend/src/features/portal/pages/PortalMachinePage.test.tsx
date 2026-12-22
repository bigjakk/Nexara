import { afterEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { toast } from "sonner";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import type { PortalAddresses, PortalMachineDetail } from "@/types/api";
import {
  ALL_PERMISSIONS,
  detail,
  restore,
  snapshots,
} from "../portal.fixtures";
import { PortalMachinePage } from "./PortalMachinePage";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());
// A phone's layout: every power action is a button in the Power panel. A
// computer's header menu has its own test at the end.
let mobile = true;
vi.mock("@/hooks/useIsMobile", () => ({ useIsMobile: () => mobile }));
// The console has its own tests (and the page's console, PortalMachinePage.console.test.tsx);
// here only whether the page offers it, and what it hands it.
vi.mock("../components/PortalConsole", () => ({
  PortalConsole: ({ wake }: { wake?: number }) => (
    <p data-wake={wake ?? 0}>console panel</p>
  ),
}));

const M = "/api/v1/portal/machines/m1";
const ADDR = `${M}/addresses`;
const online: PortalAddresses = {
  available: true,
  addresses: [{ name: "eth0", ipv4: ["192.0.2.10"], ipv6: ["2001:db8::10"] }],
};

function stub(
  machine: PortalMachineDetail,
  writes: Record<string, unknown> = {},
  addresses: PortalAddresses = online,
) {
  return stubApi({ [M]: machine, [ADDR]: addresses }, writes);
}

function renderPage() {
  return renderWithProviders(
    <Routes>
      <Route
        path="/portal/machines/:machineId"
        element={<PortalMachinePage />}
      />
    </Routes>,
    { router: { initialEntries: ["/portal/machines/m1"] } },
  );
}

afterEach(() => {
  mobile = true;
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("PortalMachinePage", () => {
  it("shows the machine, its usage, addresses, power buttons and console", async () => {
    stub(detail());
    renderPage();

    expect(
      await screen.findByRole("heading", { name: "linux01" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Running")).toBeInTheDocument();
    expect(screen.getAllByRole("progressbar")).toHaveLength(2);
    expect(screen.getByTestId("sparkline")).toBeInTheDocument();
    expect(
      await screen.findByText("192.0.2.10, 2001:db8::10"),
    ).toBeInTheDocument();
    for (const name of ["Shut down", "Force off", "Restart", "Reset"]) {
      expect(screen.getByRole("button", { name })).toBeInTheDocument();
    }
    expect(screen.queryByRole("button", { name: "Start" })).toBeNull();
    expect(screen.getByText("console panel")).toBeInTheDocument();
  });

  it.each([
    ["vm", "agent_not_running", "Install the guest agent to see addresses."],
    ["vm", "unavailable", "Addresses aren't available right now."],
    // A container has no agent to install.
    ["container", "agent_not_running", "Addresses aren't available right now."],
  ] as const)(
    "explains missing addresses for a %s (%s)",
    async (kind, reason, text) => {
      stub(detail({ kind }), {}, { available: false, reason });
      renderPage();
      expect(await screen.findByText(text)).toBeInTheDocument();
    },
  );

  it("names the system, not its code", async () => {
    stub(detail({ os: "l26" }));
    renderPage();
    expect(await screen.findByText("Linux")).toBeInTheDocument();
    expect(screen.queryByText("l26")).toBeNull();
  });

  it("keeps the page, and its console, when a poll fails", async () => {
    stub(detail());
    const { queryClient } = renderPage();
    await screen.findByText("console panel");
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response("{}", { status: 500 }))),
    );
    await queryClient.refetchQueries({ queryKey: ["portal", "machine", "m1"] });
    expect(await screen.findByText(/Could not refresh/)).toBeInTheDocument();
    expect(screen.getByText("console panel")).toBeInTheDocument();
  });

  it("switches to the not-available view when a poll finds it gone", async () => {
    stub(detail());
    const { queryClient } = renderPage();
    await screen.findByText("console panel");
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response("{}", { status: 404 }))),
    );
    await queryClient.refetchQueries({ queryKey: ["portal", "machine", "m1"] });
    expect(
      await screen.findByText("The portal is not available."),
    ).toBeInTheDocument();
    expect(screen.queryByText("console panel")).toBeNull();
  });

  it("gives a retry its own two minutes", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({
      delay: null,
      advanceTimers: vi.advanceTimersByTime,
    });
    stub(detail({ state: "stopped" }), {
      [`POST ${M}/power/start`]: { status: "requested" },
    });
    renderPage();
    const wait = () =>
      act(async () => {
        await vi.advanceTimersByTimeAsync(2 * 60 * 1000 + 1);
      });
    await user.click(await screen.findByRole("button", { name: "Start" }));
    await wait();
    expect(
      screen.getByText("Still waiting for the machine"),
    ).toBeInTheDocument();
    // Trying again replaces the request; it too must run out.
    await user.click(screen.getByRole("button", { name: "Start" }));
    expect(await screen.findByText("Requested…")).toBeInTheDocument();
    await wait();
    expect(
      screen.getByText("Still waiting for the machine"),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Start" })).toBeEnabled();
  });

  it("does not lock the buttons after a reset", async () => {
    const user = userEvent.setup({ delay: null });
    stub(detail(), { [`POST ${M}/power/restart`]: { status: "requested" } });
    renderPage();
    await user.click(await screen.findByRole("button", { name: "Reset" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Reset" }));
    await waitFor(() => {
      expect(bodiesOf("POST", `${M}/power/restart`)).toEqual([{ hard: true }]);
    });
    expect(screen.queryByText("Requested…")).toBeNull();
    expect(screen.getByRole("button", { name: "Force off" })).toBeEnabled();
  });

  it("offers nothing to change on a machine its provider suspended", async () => {
    stub(detail({ suspended: true }));
    renderPage();
    expect(
      await screen.findByText(/has suspended this machine/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Shut down" })).toBeNull();
    expect(screen.queryByText("console panel")).toBeNull();
  });

  it("asks first, sends the request, and shows Requested…", async () => {
    const user = userEvent.setup({ delay: null });
    stub(detail(), { [`POST ${M}/power/stop`]: { status: "requested" } });
    renderPage();

    await user.click(await screen.findByRole("button", { name: "Shut down" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(
      within(dialog).getByText(/asked to shut down cleanly/),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Shut down" }));

    expect(await screen.findByText("Requested…")).toBeInTheDocument();
    expect(bodiesOf("POST", `${M}/power/stop`)).toEqual([{ force: false }]);
  });

  it("starts a stopped machine without asking, and wakes the console once it runs", async () => {
    const user = userEvent.setup({ delay: null });
    stub(detail({ state: "stopped" }), {
      [`POST ${M}/power/start`]: { status: "requested" },
    });
    const { queryClient } = renderPage();
    await user.click(await screen.findByRole("button", { name: "Start" }));
    await waitFor(() => {
      expect(screen.getByText("Requested…")).toBeInTheDocument();
    });
    expect(screen.getByText("console panel")).toHaveAttribute("data-wake", "0");

    stub(detail({ state: "running" }));
    await queryClient.refetchQueries({ queryKey: ["portal", "machine", "m1"] });
    await waitFor(() => {
      expect(screen.getByText("console panel")).toHaveAttribute(
        "data-wake",
        "1",
      );
    });
  });

  it.each([
    ["already_running", "The machine is already running."],
    ["machine_busy", "The machine is busy. Try again in a minute."],
    [
      "machine_paused",
      "The machine is paused. Start resumes it; force off still works.",
    ],
    // Anything else, whatever words the server sent, reads in ours.
    ["power_failed", "The request could not be sent. Try again later."],
    ["surprise", "The request failed. Try again later."],
  ])("reports %s in fixed words", async (code, text) => {
    const user = userEvent.setup({ delay: null });
    stub(detail({ state: "stopped" }), {
      [`POST ${M}/power/start`]: () =>
        new Response(
          JSON.stringify({ error: code, message: "node pve-01 said no" }),
          {
            status: 409,
            headers: { "Content-Type": "application/json" },
          },
        ),
    });
    renderPage();
    await user.click(await screen.findByRole("button", { name: "Start" }));
    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(text);
    });
    expect(screen.queryByText("Requested…")).toBeNull();
  });

  it("says it is still waiting once two minutes pass", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({
      delay: null,
      advanceTimers: vi.advanceTimersByTime,
    });
    stub(detail({ state: "stopped" }), {
      [`POST ${M}/power/start`]: { status: "requested" },
    });
    renderPage();
    await user.click(await screen.findByRole("button", { name: "Start" }));
    expect(await screen.findByText("Requested…")).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2 * 60 * 1000 + 1);
    });
    expect(
      screen.getByText("Still waiting for the machine"),
    ).toBeInTheDocument();
    // A note, not a lock: the person can try again.
    expect(screen.getByRole("button", { name: "Start" })).toBeEnabled();
  });
});

function renderAt(path: string) {
  return renderWithProviders(
    <Routes>
      <Route path="/portal" element={<p>portal home</p>} />
      <Route
        path="/portal/machines/:machineId"
        element={<PortalMachinePage />}
      />
      {(
        ["snapshots", "backups", "people", "activity", "settings"] as const
      ).map((t) => (
        <Route
          key={t}
          path={`/portal/machines/:machineId/${t}`}
          element={<PortalMachinePage tab={t} />}
        />
      ))}
    </Routes>,
    { router: { initialEntries: [path] } },
  );
}

describe("PortalMachinePage tabs", () => {
  it.each([
    [[], ["Overview"]],
    [["snapshot.read"], ["Overview", "Snapshots"]],
    [["backup.read"], ["Overview", "Backups"]],
    [["user.read"], ["Overview", "People"]],
    [["activity.read"], ["Overview", "Activity"]],
    [["settings.password"], ["Overview", "Settings"]],
    [
      ALL_PERMISSIONS,
      ["Overview", "Snapshots", "Backups", "People", "Activity", "Settings"],
    ],
  ])("with %j the tabs are %j", async (permissions, want) => {
    stub(detail({ permissions }));
    renderAt("/portal/machines/m1");
    await screen.findByRole("heading", { name: "linux01" });
    const tabs = screen.queryAllByRole("tab").map((t) => t.textContent);
    expect(tabs).toEqual(want.length > 1 ? want : []);
  });

  it("names an open restore, and offers no power and no password reset meanwhile", async () => {
    stub(
      detail({
        permissions: ALL_PERMISSIONS,
        restore: restore({ state: "running" }),
      }),
    );
    renderAt("/portal/machines/m1");
    expect(
      await screen.findByText(/Restoring the backup from/),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/A restore is running on this machine/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Shut down" })).toBeNull();
  });

  it.each([
    [true, /looking at this machine after a restore/, {}],
    // Nothing says staff know until a notice went out.
    [false, /wait until your provider has looked.+Contact your provider/, {}],
    // A container nobody knows the state of is held too, not out of reach.
    [
      true,
      /looking at this machine after a restore/,
      { kind: "container", state: "unavailable", available: false } as const,
    ],
  ])(
    "offers no power while staff hold the machine (told %s)",
    async (told, text, over) => {
      stub(
        detail({
          ...over,
          permissions: ALL_PERMISSIONS,
          restore: restore({
            state: "done",
            outcome: "restored",
            attention: true,
            provider_told: told,
          }),
        }),
      );
      renderAt("/portal/machines/m1");
      expect(await screen.findByText(text)).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Shut down" })).toBeNull();
    },
  );

  it.each(["", "/backups"])(
    "says once, on every tab, that a container its restore removed is gone (%s)",
    async (tab) => {
      const lost = restore({
        state: "failed",
        outcome: "failed_gone",
        attention: true,
      });
      stub(
        detail({
          kind: "container",
          state: "unavailable",
          available: false,
          permissions: ALL_PERMISSIONS,
          restore: lost,
          gone: lost,
        }),
      );
      renderAt(`/portal/machines/m1${tab}`);
      expect(
        await screen.findAllByText(/the machine is gone for now/),
      ).toHaveLength(1);
      expect(screen.queryByText(/can't be reached right now/)).toBeNull();
      expect(screen.queryByText("No backups yet")).toBeNull();
    },
  );

  it("has no Settings tab on a container", async () => {
    stub(detail({ kind: "container", permissions: ALL_PERMISSIONS }));
    renderAt("/portal/machines/m1");
    await screen.findByRole("heading", { name: "linux01" });
    expect(screen.queryByRole("tab", { name: "Settings" })).toBeNull();
  });

  it("sends a tab the caller may not open to the overview", async () => {
    stub(detail({ permissions: ["control.start"] }));
    renderAt("/portal/machines/m1/people");
    expect(await screen.findByText("Details")).toBeInTheDocument();
    expect(screen.queryByText("People")).toBeNull();
  });

  it("opens a tab on its own route and goes back to the overview", async () => {
    const user = userEvent.setup({ delay: null });
    stubApi({
      [M]: detail({ permissions: ALL_PERMISSIONS }),
      [ADDR]: online,
      [`${M}/snapshots`]: snapshots(),
    });
    renderAt("/portal/machines/m1");
    await user.click(await screen.findByRole("tab", { name: "Snapshots" }));
    expect(await screen.findByText("portal-20261216-0412")).toBeInTheDocument();
    await user.click(screen.getByRole("tab", { name: "Overview" }));
    expect(await screen.findByText("Details")).toBeInTheDocument();
  });

  it("lets a member leave after a confirmation, and not an owner", async () => {
    const user = userEvent.setup({ delay: null });
    stub(detail({ is_owner: false }));
    renderAt("/portal/machines/m1");
    await user.click(
      await screen.findByRole("button", { name: "Leave this machine" }),
    );
    expect(bodiesOf("DELETE", `${M}/membership`)).toEqual([]);
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Leave",
      }),
    );
    expect(await screen.findByText("portal home")).toBeInTheDocument();
  });

  it("does not offer an owner to leave", async () => {
    stub(detail());
    renderAt("/portal/machines/m1");
    await screen.findByRole("heading", { name: "linux01" });
    expect(
      screen.queryByRole("button", { name: "Leave this machine" }),
    ).toBeNull();
  });

  // Start afresh boots a suspended container, losing the state it was paused
  // in: it asks first, then sends fresh.
  it("asks before starting a suspended container afresh", async () => {
    const user = userEvent.setup({ delay: null });
    stub(detail({ kind: "container", state: "suspended" }), {
      [`POST ${M}/power/start`]: { status: "requested" },
    });
    renderAt("/portal/machines/m1");
    await user.click(
      await screen.findByRole("button", { name: "Start afresh" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Start afresh" }),
    );
    await waitFor(() => {
      expect(bodiesOf("POST", `${M}/power/start`)).toEqual([{ fresh: true }]);
    });
  });

  it("asks once before forcing off", async () => {
    const user = userEvent.setup({ delay: null });
    stub(detail(), { [`POST ${M}/power/stop`]: { status: "requested" } });
    renderAt("/portal/machines/m1");
    await user.click(await screen.findByRole("button", { name: "Force off" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("Force off?")).toBeInTheDocument();
    expect(
      within(dialog).getByText(
        "This is like pulling the plug: unsaved work can be lost.",
      ),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Force off" }));
    await waitFor(() => {
      expect(bodiesOf("POST", `${M}/power/stop`)).toEqual([{ force: true }]);
    });
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });
});

describe("PortalMachinePage on a computer", () => {
  it("puts power in the header, the usual action on its button and the rest in its menu", async () => {
    mobile = false;
    const user = userEvent.setup({ delay: null });
    stub(detail(), { [`POST ${M}/power/restart`]: { status: "requested" } });
    renderPage();
    const header = (
      await screen.findByRole("heading", { name: "linux01" })
    ).closest("header");
    if (header === null) throw new Error("no header");
    expect(
      within(header).getByRole("button", { name: "Shut down" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("Power")).toBeNull();

    await user.click(
      within(header).getByRole("button", { name: "More power actions" }),
    );
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual([
      "Force off",
      "Restart",
      "Reset",
    ]);
    await user.click(screen.getByRole("menuitem", { name: "Restart" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Restart" }));
    expect(await within(header).findByText("Requested…")).toBeInTheDocument();
    expect(bodiesOf("POST", `${M}/power/restart`)).toEqual([{ hard: false }]);
  });
});
