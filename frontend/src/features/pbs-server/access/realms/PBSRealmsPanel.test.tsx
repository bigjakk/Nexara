import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSRealmsPanel } from "./PBSRealmsPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const REALMS = [
  { realm: "pam", type: "pam", comment: "c0", default: true },
  { realm: "realm01", type: "openid", comment: "c1" },
];

const OPENID = {
  realm: "realm01",
  "issuer-url": "https://192.0.2.50",
  "client-id": "client01",
  "client-key-set": true,
  comment: "c1",
  save_token: "v1.token01",
};

function mount() {
  grantPermissions("view:pbs", "manage:pbs", "manage:access", "delete:pbs");
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(String(path).includes("/access/domains") ? REALMS : []),
  );
  vi.mocked(apiClient.get).mockResolvedValue(OPENID);
  vi.mocked(apiClient.put).mockResolvedValue({ status: "updated" });
  renderWithProviders(<PBSRealmsPanel pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSRealmsPanel", () => {
  it("lists the realms with no Remove on pam, and an OpenID edit sends the changed key and the save token", async () => {
    const user = userEvent.setup();
    mount();

    expect(await screen.findByText("Linux PAM")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove pam" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "Edit realm01" }));
    const issuer = await screen.findByLabelText("Issuer URL");
    await waitFor(() => {
      expect(issuer).toHaveValue("https://192.0.2.50");
    });
    await user.clear(issuer);
    await user.type(issuer, "https://192.0.2.51");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/access/domains/openid/realm01",
        { "issuer-url": "https://192.0.2.51", save_token: "v1.token01" },
      );
    });
  });
});
