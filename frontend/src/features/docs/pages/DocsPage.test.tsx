import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";
import { cleanup, screen, within } from "@testing-library/react";
import { Route, Routes, useLocation } from "react-router-dom";
import { nearestScrollBox, scrollToTopWithin } from "@/lib/scroll-within";
import { stubApi } from "@/test/fetch-stub";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { DocsPage } from "./DocsPage";

// jsdom lays nothing out, so the page's scrolls are counted, not measured.
vi.mock("@/lib/scroll-within", () => ({
  nearestScrollBox: vi.fn(() => null),
  scrollToTopWithin: vi.fn(),
}));

function Where() {
  const { pathname, hash } = useLocation();
  return <output data-testid="where">{pathname + hash}</output>;
}

function renderAt(path: string) {
  stubApi({ "/api/v1/version": { version: "1.19.0" } });
  renderWithProviders(
    <Routes>
      <Route
        path="/docs/:chapter?"
        element={
          <>
            <DocsPage />
            <Where />
          </>
        }
      />
    </Routes>,
    { router: { initialEntries: [path] } },
  );
}

// The page against the real docs/ files, as the build parses them.
describe("DocsPage", () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    vi.clearAllMocks();
  });

  it("opens the chapter holding a link's anchor, at the anchor, for this build", async () => {
    renderAt("/docs/gone#veeam-backup--replication");
    expect(
      await screen.findByRole("heading", { level: 1, name: "Backup" }),
    ).toBeInTheDocument();
    const veeam = screen.getByRole("heading", {
      level: 2,
      name: "Veeam Backup & Replication",
    });
    expect(veeam).toHaveAttribute("id", "veeam-backup--replication");
    expect(scrollToTopWithin).toHaveBeenCalledWith(veeam, 16);
    expect(screen.getByTestId("where")).toHaveTextContent(
      "/docs/backup#veeam-backup--replication",
    );
    expect(
      await screen.findByText(/administration guide for Nexara 1\.19\.0/),
    ).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Chapters" });
    expect(within(nav).getByRole("link", { name: "Backup" })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  // Only the page's own box scrolls: scrollIntoView also scrolled the shell's
  // overflow-hidden column, which then stuck with a gap under the page. A link
  // to the address already shown is a new navigation, and scrolls again.
  it("finds a section and opens it at its anchor, again on a second click", async () => {
    const intoView = vi.spyOn(Element.prototype, "scrollIntoView");
    renderAt("/docs/backup");
    const user = setupUser();
    const search = screen.getByRole("searchbox", {
      name: "Search the documentation",
    });
    await user.type(search, "veeam");
    await user.click(
      await screen.findByRole("link", { name: /^Veeam Backup & Replication/ }),
    );
    expect(screen.getByTestId("where")).toHaveTextContent(
      "/docs/backup#veeam-backup--replication",
    );
    expect(search).toHaveValue("");
    const veeam = screen.getByRole("heading", {
      level: 2,
      name: "Veeam Backup & Replication",
    });
    expect(scrollToTopWithin).toHaveBeenLastCalledWith(veeam, 16);

    vi.mocked(scrollToTopWithin).mockClear();
    const nav = screen.getByRole("navigation", { name: "Chapters" });
    await user.click(
      within(nav).getByRole("link", { name: "Veeam Backup & Replication" }),
    );
    expect(scrollToTopWithin).toHaveBeenCalledWith(veeam, 16);
    expect(intoView).not.toHaveBeenCalled();
  });

  // The header's scroll padding goes on the shell's scroll box, which every
  // page shares: left on it, PageDown would page short everywhere else.
  it("takes its scroll padding off the shell's scroll box when it goes", async () => {
    const box = document.createElement("div");
    vi.mocked(nearestScrollBox).mockReturnValue(box);
    onTestFinished(() => {
      vi.mocked(nearestScrollBox).mockReturnValue(null);
    });
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(private readonly onResize: () => void) {}
        observe() {
          this.onResize();
        }
        unobserve() {}
        disconnect() {}
      },
    );
    renderAt("/docs/backup");
    await screen.findByRole("heading", { level: 1, name: "Backup" });
    expect(box.style.scrollPaddingTop).toBe("0px");
    cleanup();
    expect(box.style.scrollPaddingTop).toBe("");
  });
});
