import { beforeEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSTFATab } from "./PBSTFATab";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

function mount(tokenId: string) {
  grantPermissions("view:pbs", "manage:pbs", "manage:access", "delete:pbs");
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(
      String(path) === "/api/v1/pbs-servers"
        ? [
            {
              id: "p1",
              name: "pbs01",
              api_url: "https://192.0.2.20:8007",
              token_id: tokenId,
              tls_fingerprint: "",
              cluster_id: null,
              created_at: "",
              updated_at: "",
            },
          ]
        : [
            {
              userid: "alice@pbs",
              "totp-locked": true,
              entries: [
                { type: "totp", id: "e1", description: "phone", created: 1700000000 },
              ],
            },
          ],
    ),
  );
  renderWithProviders(<PBSTFATab pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

it("disables Edit and Remove, with PBS's reason, for a token that is not root@pam's", async () => {
  mount("nexara@pbs!token01");

  expect(await screen.findByText("phone")).toBeInTheDocument();
  expect(screen.getByText("Locked")).toBeInTheDocument();
  expect(screen.getByText(/Nexara holds none/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: /^Edit alice@pbs/ })).toBeDisabled();
  expect(screen.getByRole("button", { name: /^Remove alice@pbs/ })).toBeDisabled();
});

it("enables them for a root@pam token", async () => {
  mount("root@pam!token01");

  expect(await screen.findByText("phone")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: /^Edit alice@pbs/ })).toBeEnabled();
});
