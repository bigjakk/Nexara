import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen } from "@testing-library/react";
import { listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { PBSOtherTab } from "./PBSOtherTab";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("PBS Other on an older server", () => {
  it("has no Consent text before PBS 3.2.12", async () => {
    grantPermissions("view:pbs", "manage:pbs");
    stubApi({
      "/api/v1/pbs-servers": listOf([]),
      "/api/v1/pbs-servers/p1/node-status": {
        version: "3.2",
        release: "5",
        repoid: "x",
        status: null,
      },
      "/api/v1/pbs-servers/p1/node/options": {
        config: {},
        save_token: "v1.tok",
      },
    });
    renderWithProviders(<PBSOtherTab pbsId="p1" />);
    expect(
      await screen.findByLabelText("Email from address"),
    ).toBeInTheDocument();
    await vi.waitFor(() => {
      expect(screen.queryByLabelText("Consent text")).toBeNull();
    });
  });
});

describe("PBS Other WebAuthn", () => {
  it.each([
    [
      {
        rp: "pbs-rp",
        origin: "https://pbs.example.com:8007",
        id: "example.com",
      },
      "pbs-rp",
    ],
    [{}, "Not configured"],
  ])("shows PBS's settings read-only: %j", async (webauthn, text) => {
    grantPermissions("view:pbs", "manage:pbs");
    stubApi({
      "/api/v1/pbs-servers": listOf([]),
      "/api/v1/pbs-servers/p1/node/options": { config: {}, save_token: "t" },
      "/api/v1/pbs-servers/p1/webauthn": webauthn,
    });
    renderWithProviders(<PBSOtherTab pbsId="p1" />);
    expect(await screen.findByText("Relying Party")).toBeInTheDocument();
    expect((await screen.findAllByText(text)).length).toBeGreaterThan(0);
    expect(screen.getAllByText("Origin").length).toBeGreaterThan(0);
  });
});
