import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSCertificateBanner } from "./PBSCertificateBanner";
import type { PBSPinnedCertificate } from "./api/pbs-certificate-queries";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const LIVE =
  "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99";
const DAY = 86_400;

function certificate(
  over: Partial<PBSPinnedCertificate>,
  daysLeft = 300,
): PBSPinnedCertificate {
  const now = Math.floor(Date.now() / 1000);
  return {
    pinned: true,
    pinned_fingerprint: LIVE,
    matches_pin: true,
    secret_needed: false,
    storage_fingerprint: LIVE,
    live: {
      fingerprint: LIVE,
      not_before: now - 100 * DAY,
      not_after: now + daysLeft * DAY,
      subject: "CN=pbs01.example.com",
      issuer: "CN=pbs01.example.com",
      ca_verified: false,
    },
    ...over,
  };
}

function mount(cert: PBSPinnedCertificate, permissions = ["manage:pbs"]) {
  grantPermissions(...permissions);
  vi.mocked(apiClient.list).mockResolvedValue([
    {
      id: "p1",
      name: "pbs01",
      api_url: "https://192.0.2.20:8007",
      token_id: "nexara@pbs!token01",
      tls_fingerprint: cert.pinned_fingerprint,
      cluster_id: null,
    },
  ]);
  vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
    String(path).endsWith("/pinned-certificate")
      ? Promise.resolve(cert)
      : Promise.resolve({}),
  );
  vi.mocked(apiClient.put).mockResolvedValue({ updated: true });
  return renderWithProviders(<PBSCertificateBanner pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSCertificateBanner", () => {
  // The Trust step is the only way the pin moves: it sends the fingerprint the
  // dialog showed, so the server can refuse if the certificate changed again.
  it("opens the Trust step for a changed certificate and trusts the fingerprint shown", async () => {
    const served =
      "11:22:33:44:55:66:77:88:99:00:11:22:33:44:55:66:77:88:99:00:11:22:33:44:55:66:77:88:99:00:AA:BB";
    const user = userEvent.setup();
    mount(
      certificate({
        matches_pin: false,
        live: { ...certificate({}).live, fingerprint: served },
      }),
    );

    expect(
      await screen.findByText(
        "The certificate of pbs01 changed, and Nexara still pins the old one.",
      ),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Compare and trust" }));
    expect(await screen.findByText(served)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Trust" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/pinned-certificate",
        { fingerprint: served, pinned_fingerprint: LIVE },
      );
    });
  });

  // A pin change needs the stored token secret unless PBS attested the certificate:
  // the dialog asks for it when the server says so, and sends it.
  it("asks for the token secret when trusting needs it, and sends it", async () => {
    const served =
      "11:22:33:44:55:66:77:88:99:00:11:22:33:44:55:66:77:88:99:00:11:22:33:44:55:66:77:88:99:00:AA:BB";
    const user = userEvent.setup();
    mount(
      certificate({
        matches_pin: false,
        secret_needed: true,
        live: { ...certificate({}).live, fingerprint: served },
      }),
    );
    await user.click(
      await screen.findByRole("button", { name: "Compare and trust" }),
    );
    expect(await screen.findByText(served)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Trust" })).toBeDisabled();
    await user.type(screen.getByLabelText("API token secret"), "s3cret");
    await user.click(screen.getByRole("button", { name: "Trust" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/pinned-certificate",
        {
          fingerprint: served,
          pinned_fingerprint: LIVE,
          token_secret: "s3cret",
        },
      );
    });
  });

  // A server with no pin is trusted through the system CAs: once they no longer
  // vouch for what it serves, Trust pins it; while they do, or when it merely
  // expired (renew it), there is nothing to trust, only the expiry line.
  it.each([
    [
      "no longer vouches",
      false,
      12,
      /No trusted CA vouches for .* pbs01/,
      true,
    ],
    ["vouches", true, 12, /pbs01 expires on/, false],
    ["refuses an expired one", false, -3, /pbs01 expired on/, false],
  ])(
    "an unpinned server whose CA %s",
    async (_, caVerified, daysLeft, text, trusts) => {
      const user = userEvent.setup();
      const live = {
        ...certificate({}, daysLeft).live,
        ca_verified: caVerified,
      };
      mount(
        certificate({
          pinned: false,
          pinned_fingerprint: "",
          matches_pin: false,
          live,
        }),
      );
      expect(await screen.findByText(text)).toBeInTheDocument();
      if (!trusts) {
        expect(screen.queryByRole("button")).toBeNull();
        return;
      }
      await user.click(
        screen.getByRole("button", { name: "Compare and trust" }),
      );
      expect(await screen.findByText(LIVE)).toBeInTheDocument();
      await user.click(screen.getByRole("button", { name: "Trust" }));
      await waitFor(() => {
        expect(apiClient.put).toHaveBeenCalledWith(
          "/api/v1/pbs-servers/p1/pinned-certificate",
          { fingerprint: LIVE, pinned_fingerprint: "" },
        );
      });
    },
  );

  it.each([
    ["expires within 30 days", 12, "expires on", true],
    ["has expired", -3, "expired on", true],
    ["is not due for a month", 90, "", false],
  ])("a certificate that %s", async (_, daysLeft, text, shown) => {
    mount(certificate({}, daysLeft));
    if (shown) {
      expect(
        await screen.findByText(new RegExp(`pbs01 ${text}`)),
      ).toBeInTheDocument();
      // Nothing to trust: the pin matches.
      expect(screen.queryByRole("button")).toBeNull();
    } else {
      await waitFor(() => {
        expect(apiClient.get).toHaveBeenCalled();
      });
      expect(screen.queryByRole("alert")).toBeNull();
    }
  });
});
