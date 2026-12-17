import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { Route, Routes } from "react-router-dom";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { ALL_CONTROLS, detail } from "../portal.fixtures";
import { PortalConsolePage } from "./PortalConsolePage";

// The console has its own tests; here only which one the page runs, and
// that its controls get a place in the page's toolbar.
vi.mock("../components/PortalConsole", async () => {
  const { createPortal } = await import("react-dom");
  return {
    PortalConsole: (p: {
      variant?: string;
      running: boolean;
      toolbarSlot?: HTMLElement | null;
    }) => (
      <>
        <p>{`console ${p.variant ?? "panel"} ${p.running ? "running" : "stopped"}`}</p>
        {p.toolbarSlot instanceof HTMLElement &&
          createPortal(<span>console controls</span>, p.toolbarSlot)}
      </>
    ),
  };
});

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
    expect(
      await within(screen.getByRole("banner")).findByText("console controls"),
    ).toBeInTheDocument();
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
