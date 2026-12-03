import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { Route, Routes } from "react-router-dom";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import type { PBSServer } from "@/features/backup/types/backup";
import { PBSServerPage } from "./PBSServerPage";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const SERVER: PBSServer = {
  id: "p1",
  name: "pbs01",
  api_url: "https://192.0.2.20:8007",
  token_id: "nexara@pbs!token01",
  tls_fingerprint: "",
  cluster_id: null,
  created_at: "",
  updated_at: "",
};

const NODE_STATUS = {
  version: "4.2",
  release: "14",
  repoid: "0123abcd",
  status: null,
  status_refused: true,
};

const need = (id: string, held: boolean | null) => ({
  id,
  path: "/system/status",
  privilege: "Sys.Audit",
  for: "Server status",
  held,
});

function mountPage(
  url: string,
  permissions: string[],
  probe: unknown = new Error("no probe"),
  pinned: unknown = new Error("no certificate"),
) {
  grantPermissions(...permissions);
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(String(path) === "/api/v1/pbs-servers" ? [SERVER] : []),
  );
  vi.mocked(apiClient.get).mockImplementation((path: unknown) => {
    if (String(path).endsWith("/permissions")) {
      return probe instanceof Error
        ? Promise.reject(probe)
        : Promise.resolve(probe);
    }
    if (String(path).endsWith("/pinned-certificate")) {
      return pinned instanceof Error
        ? Promise.reject(pinned)
        : Promise.resolve(pinned);
    }
    // The Dashboard's cards read their own routes.
    if (String(path).includes("/task-summary")) {
      return Promise.resolve({
        days: 30,
        counts: {},
        longest: [],
        truncated: false,
      });
    }
    if (String(path).endsWith("/subscription")) {
      return Promise.resolve({ status: "notfound", signed: false });
    }
    return Promise.resolve(NODE_STATUS);
  });
  vi.mocked(apiClient.page).mockResolvedValue({ items: [], total: 0 });
  renderWithProviders(
    <Routes>
      <Route path="/backup/pbs/:pbsId" element={<PBSServerPage />} />
    </Routes>,
    { router: { initialEntries: [url] } },
  );
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSServerPage", () => {
  it("names the server and opens the tab ?tab= names", async () => {
    mountPage("/backup/pbs/p1?tab=tasks", ["view:pbs", "view:backup"]);

    expect(
      await screen.findByRole("heading", { name: "pbs01" }),
    ).toBeInTheDocument();
    expect(screen.getByText("https://192.0.2.20:8007")).toBeInTheDocument();
    // The crumb returns to this server on Backup, not to the first one.
    expect(screen.getByRole("link", { name: "Backup" })).toHaveAttribute(
      "href",
      "/backup?provider=pbs&server=p1",
    );
    expect(await screen.findByText("4.2.14")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Tasks" })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  it("opens the Dashboard for an unknown tab", async () => {
    mountPage("/backup/pbs/p1?tab=nope", ["view:pbs", "view:backup"]);

    expect(
      await screen.findByRole("link", { name: "Dashboard" }),
    ).toHaveAttribute("aria-current", "page");
  });

  it("leaves a tab the caller may not use out of the list and the select", async () => {
    // History needs view:audit and view:task as well.
    mountPage("/backup/pbs/p1", ["view:pbs", "view:backup"]);

    await screen.findByRole("link", { name: "Dashboard" });
    expect(screen.getByRole("option", { name: "Tasks" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "History" })).toBeNull();
    expect(screen.queryByRole("option", { name: "History" })).toBeNull();
  });

  // The probe, not the datastore read, tells the header's three states apart;
  // a privilege PBS could not be asked about is not counted missing.
  it.each([
    [
      "takes the token, short of two privileges",
      {
        reachable: true,
        authenticated: true,
        needs: [need("a", false), need("b", false), need("c", null)],
      },
      ["Connected", "2 privileges missing"],
    ],
    [
      "refuses the token",
      { reachable: true, authenticated: false, needs: [] },
      ["Not authenticated"],
    ],
    [
      "does not answer",
      { reachable: false, authenticated: false, needs: [] },
      ["Unreachable"],
    ],
  ])("shows a server that %s", async (_, probe, texts) => {
    mountPage("/backup/pbs/p1", ["view:pbs", "view:backup"], {
      version: "4.2.14",
      message: "",
      ...probe,
    });

    for (const text of texts) {
      expect(await screen.findByText(text)).toBeInTheDocument();
    }
  });

  // A certificate that no longer matches the pin makes PBS refuse Nexara, so the
  // probe answers unreachable with no needs: the banner and Trust must still show.
  it("renders with the certificate banner when the server's certificate changed", async () => {
    const fp =
      "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99";
    mountPage(
      "/backup/pbs/p1",
      ["view:pbs", "manage:pbs", "view:backup"],
      {
        reachable: false,
        authenticated: false,
        version: "",
        message: "",
        needs: null,
      },
      {
        pinned: true,
        pinned_fingerprint: fp,
        matches_pin: false,
        live: {
          fingerprint: fp.replace("AA", "11"),
          not_before: 1,
          not_after: 4_000_000_000,
          subject: "",
          issuer: "",
          ca_verified: false,
        },
      },
    );

    expect(await screen.findByText("Unreachable")).toBeInTheDocument();
    expect(
      await screen.findByRole("button", { name: "Compare and trust" }),
    ).toBeInTheDocument();
  });
});
