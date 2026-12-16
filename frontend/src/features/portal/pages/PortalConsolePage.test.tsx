import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { Route, Routes } from "react-router-dom";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { ALL_CONTROLS, detail } from "../portal.fixtures";
import { PortalConsolePage } from "./PortalConsolePage";

// The console has its own tests; here only which one the page runs.
vi.mock("../components/PortalConsole", () => ({
  PortalConsole: (p: { variant?: string; running: boolean }) => (
    <p>{`console ${p.variant ?? "panel"} ${p.running ? "running" : "stopped"}`}</p>
  ),
}));

const M = "/api/v1/portal/machines/m1";

function renderPage() {
  return renderWithProviders(
    <Routes>
      <Route
        path="/portal/machines/:machineId/console"
        element={<PortalConsolePage />}
      />
    </Routes>,
    { router: { initialEntries: ["/portal/machines/m1/console"] } },
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  document.title = "";
});

describe("PortalConsolePage", () => {
  it("runs the machine's console on a page of its own, named after it", async () => {
    stubApi({ [M]: detail() });
    renderPage();
    expect(
      await screen.findByRole("heading", { name: "linux01" }),
    ).toBeInTheDocument();
    expect(screen.getByText("console page running")).toBeInTheDocument();
    await waitFor(() => {
      expect(document.title).toMatch(/^Console: linux01 · /);
    });
  });

  it.each([
    ["it cannot see", {}, "The portal is not available."],
    [
      "its provider suspended",
      { [M]: detail({ suspended: true }) },
      "Your provider has suspended this machine. You can look, but not change it.",
    ],
    [
      "it may not use the console of",
      {
        [M]: detail({
          permissions: ALL_CONTROLS.filter((p) => p !== "control.console"),
        }),
      },
      "You can't use this machine's console.",
    ],
  ])("runs no console for a machine %s", async (_n, reads, text) => {
    stubApi(reads);
    renderPage();
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(screen.queryByText(/^console /)).toBeNull();
  });
});
