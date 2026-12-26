import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import {
  haStartEntries,
  removedClusterEntry,
} from "@/test/audit-entry.fixtures";
import type { AuditLogEntry } from "@/features/audit/api/audit-queries";
import { AuditLogPanel } from "./AuditLogPanel";
import {
  useEvents,
  useAuditActions,
  useAuditUsers,
  buildExportUrl,
} from "../api/events-queries";
import { useClusters } from "@/features/dashboard/api/dashboard-queries";
import { usePermissions } from "@/hooks/usePermissions";

vi.mock("../api/events-queries", () => ({
  useEvents: vi.fn(),
  useAuditActions: vi.fn(),
  useAuditUsers: vi.fn(),
  buildExportUrl: vi.fn(),
}));
// The download never settles, so the test reads only which filters it was asked for.
vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(
    {},
    { apiFetch: vi.fn(() => new Promise<Response>(() => {})) },
  ),
);
vi.mock("@/features/dashboard/api/dashboard-queries", () => ({
  useClusters: vi.fn(),
}));
vi.mock("@/hooks/usePermissions", () => ({
  usePermissions: vi.fn(),
}));
// The card has its own tests. Here the only question is whether the panel
// mounts it.
vi.mock("./SyslogConfigCard", () => ({
  SyslogConfigCard: () => <p>syslog card</p>,
}));

/**
 * Serves an empty audit log to a user holding exactly `held`, of which
 * `installWide` is held on the whole install. The permission answers are
 * worked out from them, so a panel that asked about the wrong permission
 * would get the wrong answer rather than a blanket yes.
 */
function renderFor(
  held: string[],
  items: AuditLogEntry[] = [],
  actions: string[] = [],
  installWide: string[] = held,
) {
  const has = (action: string, resource: string) =>
    held.includes(`${action}:${resource}`);
  vi.mocked(usePermissions).mockReturnValue({
    hasPermission: has,
    hasGlobalPermission: (action: string, resource: string) =>
      installWide.includes(`${action}:${resource}`),
    canView: (resource: string) => has("view", resource),
    canManage: (resource: string) => has("manage", resource),
  } as unknown as ReturnType<typeof usePermissions>);
  vi.mocked(useClusters).mockReturnValue({
    data: [],
  } as unknown as ReturnType<typeof useClusters>);
  vi.mocked(useAuditActions).mockReturnValue({
    data: actions,
  } as unknown as ReturnType<typeof useAuditActions>);
  vi.mocked(useAuditUsers).mockReturnValue({
    data: [
      { id: "u1", email: "", display_name: "Alice", removed: true },
      { id: "u2", email: "", display_name: "Erin", removed: false },
      { id: "u3", email: "", display_name: "Dave", removed: false },
    ],
  } as unknown as ReturnType<typeof useAuditUsers>);
  vi.mocked(useEvents).mockReturnValue({
    data: { items, total: items.length },
    isLoading: false,
    error: null,
  } as unknown as ReturnType<typeof useEvents>);
  renderWithProviders(<AuditLogPanel />);
}

describe("AuditLogPanel", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it.each(["PBS server", "Veeam server", "Veeam job", "Veeam session"])(
    "offers %s in the Resource Type filter, as the rows filed under it need",
    (label) => {
      renderFor(["view:audit"]);

      expect(screen.getByRole("option", { name: label })).toBeInTheDocument();
    },
  );

  // The server sends them in key order, which the labels no longer follow.
  it("lists the Action filter's options in the order of their labels", () => {
    renderFor(
      ["view:audit"],
      [],
      ["console_token_mint", "login", "migrate_running"],
    );

    const select = screen.getByRole("combobox", { name: "Action" });
    expect(
      within(select)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["All actions", "Console opened", "Migration", "Signed in"]);
  });

  it("lists the User filter's accounts by name, the deleted ones last", () => {
    renderFor(["view:audit"]);

    const select = screen.getByRole("combobox", { name: "User" });
    expect(
      within(select)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["All users", "Dave", "Erin", "Alice (deleted)"]);
  });

  it("shows the syslog card to a user who can manage the audit log", () => {
    renderFor(["view:audit", "manage:audit"]);

    expect(screen.getByText("syslog card")).toBeInTheDocument();
  });

  it("shows the entry of a removed cluster under the name it was recorded against", () => {
    renderFor(["view:audit"], [removedClusterEntry]);

    expect(screen.getByText("linux01")).toBeInTheDocument();
    expect(screen.getByText("cluster01 (removed)")).toBeInTheDocument();
  });

  it("names whom a machine was shared with", () => {
    renderFor(
      ["view:audit"],
      [
        {
          ...removedClusterEntry,
          action: "portal_member_add",
          target_user_email: "bob@example.com",
        },
      ],
    );
    expect(screen.getByText("Shared with bob@example.com")).toBeInTheDocument();
  });

  it("names the route a refused request asked for", () => {
    renderFor(
      ["view:audit"],
      [
        {
          ...removedClusterEntry,
          action: "request_refused",
          resource_type: "auth",
          resource_name: "",
          details: JSON.stringify({ method: "PUT", route: "/api/v1/vms/:id" }),
        },
      ],
    );
    expect(screen.getByText("PUT /api/v1/vms/:id")).toBeInTheDocument();
  });

  it("marks an HA request and the HA manager's task, and says who asked for it", () => {
    renderFor(["view:audit"], haStartEntries);

    expect(screen.getByText("HA request")).toBeInTheDocument();
    expect(screen.getByText("HA manager · for Ops")).toBeInTheDocument();
  });

  it("marks a failed or running task's entry, and leaves a completed one quiet", () => {
    renderFor(
      ["view:audit"],
      [
        { ...removedClusterEntry, id: "a", task_status: "failed" },
        { ...removedClusterEntry, id: "b", task_status: "running" },
        { ...removedClusterEntry, id: "c", task_status: "completed" },
      ],
    );

    expect(screen.getByText("Failed")).toBeInTheDocument();
    expect(screen.getByText("Running")).toBeInTheDocument();
    expect(screen.queryByText("Completed")).not.toBeInTheDocument();
  });

  it("exports under the source and severity filters the list is read with", async () => {
    const user = userEvent.setup();
    renderFor(["view:audit"]);

    await user.selectOptions(screen.getByLabelText("Source"), "proxmox");
    await user.click(screen.getByRole("button", { name: "Error" }));
    await user.click(screen.getByRole("button", { name: "Export" }));
    await user.click(await screen.findByRole("menuitem", { name: "CSV" }));

    const filters = { source: "proxmox", severity: "error" };
    expect(useEvents).toHaveBeenLastCalledWith(
      expect.objectContaining(filters),
    );
    expect(buildExportUrl).toHaveBeenCalledWith(
      "csv",
      expect.objectContaining(filters),
    );
  });

  it("leaves the syslog card out for a Viewer, whose every read of it would 403", () => {
    // view:audit opens this tab; the syslog routes all need manage:audit.
    renderFor(["view:audit"]);

    // The panel itself did render, so the card's absence is the gate's doing.
    expect(screen.getByRole("button", { name: "Export" })).toBeInTheDocument();
    expect(screen.queryByText("syslog card")).not.toBeInTheDocument();
  });

  it("leaves the syslog card out for manage:audit held on a cluster only", () => {
    // Every syslog route takes manage:audit install-wide (registry_audit.go).
    renderFor(["view:audit", "manage:audit"], [], [], ["view:audit"]);

    expect(screen.getByRole("button", { name: "Export" })).toBeInTheDocument();
    expect(screen.queryByText("syslog card")).not.toBeInTheDocument();
  });
});
