import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { PBSCertificatesPanel } from "./PBSCertificatesPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const SERVED =
  "11:22:33:44:55:66:77:88:99:00:11:22:33:44:55:66:77:88:99:00:11:22:33:44:55:66:77:88:99:00:AA:BB";
const PINNED =
  "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99";

const CERT = {
  filename: "proxy.pem",
  fingerprint: PINNED,
  subject: "CN=pbs01.example.com",
  issuer: "CN=pbs01.example.com",
  notbefore: 1_700_000_000,
  notafter: 4_000_000_000,
  san: ["pbs01.example.com"],
  "public-key-type": "RSA",
  "public-key-bits": 4096,
  pem: "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n",
};

function mount(
  permissions: string[],
  { notBefore = 1_700_000_000, ...pin } = {
    pinned: true,
    pinned_fingerprint: PINNED,
  } as { pinned: boolean; pinned_fingerprint: string; notBefore?: number },
) {
  grantPermissions(...permissions);
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(
      String(path) === "/api/v1/pbs-servers"
        ? [{ id: "p1", name: "pbs01", cluster_id: null }]
        : [CERT],
    ),
  );
  vi.mocked(apiClient.get).mockResolvedValue({
    ...pin,
    matches_pin: false,
    live: {
      fingerprint: SERVED,
      not_before: notBefore,
      not_after: 4_000_000_000,
      subject: "CN=pbs01.example.com",
      issuer: "CN=pbs01.example.com",
      ca_verified: false,
    },
  });
  vi.mocked(apiClient.post).mockResolvedValue({
    attested_fingerprint: SERVED,
    certificates: [CERT],
  });
  return renderWithProviders(<PBSCertificatesPanel pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSCertificatesPanel", () => {
  // An upload changes the fingerprint Nexara pins, so it ends in the Trust step
  // with the fingerprint PBS named for what it now serves.
  it("ends an upload in the Trust dialog showing the attested fingerprint", async () => {
    const user = userEvent.setup();
    mount(["view:pbs", "manage:pbs", "manage:certificate"]);

    await user.click(
      await screen.findByRole("button", { name: /Upload custom certificate/ }),
    );
    await user.type(
      await screen.findByLabelText("Certificate chain"),
      "-----BEGIN CERTIFICATE-----",
    );
    await user.click(screen.getByRole("button", { name: "Upload" }));

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/node/certificates/custom",
        { certificates: "-----BEGIN CERTIFICATE-----" },
      );
    });
    expect(
      await screen.findByText(
        "PBS reported this fingerprint when the certificate was changed here.",
      ),
    ).toBeInTheDocument();
    expect(await screen.findByText(SERVED)).toBeInTheDocument();
  });

  // A server with no pin is trusted through the system CAs: a delete leaves it a
  // self-signed certificate they do not vouch for, so the Trust step follows.
  it("ends a delete on an unpinned server in the Trust dialog", async () => {
    const user = userEvent.setup();
    // Made by PBS a moment ago: a browser clock behind it still asks.
    mount(["view:pbs", "manage:pbs", "manage:certificate"], {
      pinned: false,
      pinned_fingerprint: "",
      notBefore: Math.floor(Date.now() / 1000) + 5,
    });
    vi.mocked(apiClient.delete).mockResolvedValue(undefined);

    await user.click(
      await screen.findByRole("button", { name: /Delete custom certificate/ }),
    );
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Delete custom certificate",
      }),
    );
    expect(
      await screen.findByText("None: the system CAs vouched for it"),
    ).toBeInTheDocument();
  });

  // Writes need manage:certificate beside manage:pbs; reading needs neither.
  it("shows the certificate and no write buttons without manage:certificate", async () => {
    mount(["view:pbs", "manage:pbs"]);

    expect(await screen.findByText("proxy.pem")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Upload/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /Delete/ })).toBeNull();
  });

  // PBS's refusal is a sentence on the tab, not an exception that takes the page down.
  it("shows PBS's sentence when the token may not read the certificates", async () => {
    mount(["view:pbs"]);
    vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
      String(path) === "/api/v1/pbs-servers"
        ? Promise.resolve([{ id: "p1", name: "pbs01", cluster_id: null }])
        : Promise.reject(
            new ApiClientError(403, {
              error: "forbidden",
              message:
                "PBS refused: permission check failed. Nexara's token needs Sys.Modify on /system/certificates.",
            }),
          ),
    );
    renderWithProviders(<PBSCertificatesPanel pbsId="p1" />);

    expect(
      await screen.findAllByText(/PBS refused: permission check failed/),
    ).not.toHaveLength(0);
  });
});
