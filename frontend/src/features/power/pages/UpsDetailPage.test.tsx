import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { useAuthStore } from "@/stores/auth-store";
import { grantScopedPermissions } from "@/test/permissions";
import { nutServer, upsDevice, upsFeed } from "../power.fixtures";
import { UpsDetailPage } from "./UpsDetailPage";

vi.mock("@/lib/api-client", async () => (await import("@/test/mocks")).apiClientMock());

describe("UpsDetailPage", () => {
  it("lists upsd's variables with their descriptions and filters them", async () => {
    vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
      Promise.resolve(
        String(path).includes("/metrics")
          ? { range: "1h", bucket_seconds: 10, points: [] }
          : upsDevice({
              description: "Rack UPS",
              vars: { "battery.charge": "100", "input.voltage": "230.4", "ups.status": "OL" },
              var_descriptions: { "input.voltage": "Input voltage (V)" },
            }),
      ),
    );
    vi.mocked(apiClient.list).mockResolvedValue([]);
    const user = userEvent.setup();
    renderWithProviders(
      <Routes>
        <Route path="/power/:upsId" element={<UpsDetailPage />} />
      </Routes>,
      { router: { initialEntries: ["/power/u1"] } },
    );

    await user.click(await screen.findByRole("tab", { name: "Variables (3)" }));
    expect(screen.getByText("battery.charge")).toBeInTheDocument();
    await user.type(screen.getByLabelText("Filter variables"), "input");
    expect(screen.queryByText("battery.charge")).not.toBeInTheDocument();
    expect(screen.getByText("Input voltage (V)")).toBeInTheDocument();
  });

  beforeEach(() => {
    useAuthStore.setState({ globalPermissions: [], permissions: [] });
  });

  // Set shows where the server would take it: for manage:ups alone, a variable
  // that only describes the UPS, not one that can change its power.
  it("offers Set where the caller may set a variable, and opens its dialog", async () => {
    useAuthStore.setState({ globalPermissions: ["view:ups", "manage:ups"] });
    vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
      Promise.resolve(
        String(path).includes("/metrics")
          ? { range: "1h", bucket_seconds: 10, points: [] }
          : upsDevice({
              vars: { "device.location": "", "battery.charge.low": "10" },
              writable: [
                { name: "device.location", value: "", type: "string", max_len: 32, editable: true, affects_power: false, confirm: "" },
                { name: "battery.charge.low", value: "10", type: "string", max_len: 10, editable: true, affects_power: true, confirm: "plain" },
              ],
            }),
      ),
    );
    vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
      Promise.resolve(String(path).includes("nut-servers") ? [nutServer({ has_password: true })] : []),
    );
    const user = userEvent.setup();
    renderWithProviders(
      <Routes>
        <Route path="/power/:upsId" element={<UpsDetailPage />} />
      </Routes>,
      { router: { initialEntries: ["/power/u1"] } },
    );

    await user.click(await screen.findByRole("tab", { name: "Variables (2)" }));
    const set = await screen.findByRole("button", { name: "Set device.location" });
    // Before the dialog opens: a modal hides the page from these queries.
    expect(screen.queryByRole("button", { name: "Set battery.charge.low" })).not.toBeInTheDocument();
    await user.click(set);
    expect(await screen.findByRole("dialog")).toHaveTextContent("device.location");
  });

  // The Powers tab judges each node, and removing one says what it costs: its
  // login will not add it back.
  it("shows what the UPS powers and removes a node with its consequence spelled out", async () => {
    useAuthStore.setState({ globalPermissions: ["view:ups", "manage:ups"] });
    vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
      Promise.resolve(
        String(path).includes("/metrics")
          ? { range: "1h", bucket_seconds: 10, points: [] }
          : upsDevice({
              feeds: [
                upsFeed(),
                upsFeed({ id: "f2", node_name: "pve-03", protection: "not_protected", login_address: "" }),
                upsFeed({ id: "f3", kind: "label", label: "Core switch", node_name: "", cluster_id: null, node_id: null, protection: "", login_address: "", source: "manual" }),
              ],
              clients: [{ address: "192.0.2.11", connections: 1, missed: 0, first_seen_at: "", last_seen_at: "", cluster_id: "c1", node_name: "pve-01" }],
              clients_listed_at: new Date().toISOString(),
            }),
      ),
    );
    vi.mocked(apiClient.list).mockResolvedValue([]);
    vi.mocked(apiClient.delete).mockResolvedValue(undefined);
    const user = userEvent.setup();
    renderWithProviders(
      <Routes>
        <Route path="/power/:upsId" element={<UpsDetailPage />} />
      </Routes>,
      { router: { initialEntries: ["/power/u1"] } },
    );

    await user.click(await screen.findByRole("tab", { name: /Powers \(3\)/ }));
    expect(screen.getByText("Protected")).toBeInTheDocument();
    expect(screen.getByText("Not protected")).toBeInTheDocument();
    expect(screen.getByText("Core switch")).toBeInTheDocument();
    expect(screen.getAllByText("192.0.2.11").length).toBeGreaterThan(0);

    await user.click(screen.getByRole("button", { name: "Remove pve-03 (cluster01)" }));
    expect(await screen.findByText(/A upsmon login from it will not add it back/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(apiClient.delete).toHaveBeenCalledWith(expect.stringContaining("/ups-devices/u1/feeds/f2"));
  });

  // Adding what a UPS powers by hand takes manage:ups install-wide.
  it.each([
    { perms: ["view:ups"], can: false },
    { perms: ["view:ups", "manage:ups"], can: true },
  ])("asks for a node by hand only of a role that may add one: $perms", async ({ perms, can }) => {
    useAuthStore.setState({ globalPermissions: perms });
    vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
      Promise.resolve(String(path).includes("/metrics") ? { range: "1h", bucket_seconds: 10, points: [] } : upsDevice({ feeds: [] })),
    );
    vi.mocked(apiClient.list).mockResolvedValue([]);
    const user = userEvent.setup();
    renderWithProviders(
      <Routes>
        <Route path="/power/:upsId" element={<UpsDetailPage />} />
      </Routes>,
      { router: { initialEntries: ["/power/u1"] } },
    );

    await user.click(await screen.findByRole("tab", { name: /Powers \(0\)/ }));
    expect(screen.getByText(/^Nothing yet\./)).toBeInTheDocument();
    expect(screen.queryByText(/add a node without upsmon by hand/) !== null).toBe(can);
  });

  // A global History: offered with view:audit held install-wide, read from the
  // UPS's own route.
  it("offers the UPS's History and reads it from the UPS's route", async () => {
    grantScopedPermissions({ installWide: ["view:ups", "view:audit"], onCluster: ["view:task"] });
    vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
      Promise.resolve(String(path).includes("/metrics") ? { range: "1h", bucket_seconds: 10, points: [] } : upsDevice()),
    );
    vi.mocked(apiClient.list).mockResolvedValue([]);
    vi.mocked(apiClient.page).mockResolvedValue({ items: [], total: 0 });
    const user = userEvent.setup();
    renderWithProviders(
      <Routes>
        <Route path="/power/:upsId" element={<UpsDetailPage />} />
      </Routes>,
      { router: { initialEntries: ["/power/u1"] } },
    );

    await user.click(await screen.findByRole("tab", { name: "History" }));
    expect(await screen.findByText(/Nothing was recorded in this time/)).toBeInTheDocument();
    expect(String(vi.mocked(apiClient.page).mock.calls[0]?.[0])).toMatch(/^\/api\/v1\/ups-devices\/u1\/history\?/);
  });
});
