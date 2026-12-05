import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { PBSS3EndpointsTab } from "./PBSS3EndpointsTab";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const ENDPOINT = {
  id: "endpoint01",
  endpoint: "s3.example.com",
  region: "region-01",
  "access-key-set": true,
  "secret-key-set": true,
  save_token: "v1.token01",
};

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("view:pbs", "manage:pbs", "delete:pbs");
  vi.mocked(apiClient.list).mockResolvedValue([ENDPOINT]);
  vi.mocked(apiClient.get).mockResolvedValue({ version: "4.2", release: "14" });
  vi.mocked(apiClient.put).mockResolvedValue({});
});

describe("PBSS3EndpointsTab", () => {
  // An emptied Region is cleared with delete once both keys are entered again,
  // and the id travels in the path only, never the body.
  it("clears an emptied field on edit, with the key again and the id only in the path", async () => {
    const user = setupUser();
    renderWithProviders(<PBSS3EndpointsTab pbsId="p1" />);

    await user.click(await screen.findByRole("button", { name: "Edit" }));
    await user.clear(await screen.findByLabelText("Region"));
    // The stored keys would go to a changed setting: the secret key is asked again.
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.type(screen.getByLabelText("Secret Key"), "secret-value-01");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.type(screen.getByLabelText("Access Key"), "access-value-01");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/s3-endpoints/endpoint01",
        {
          "access-key": "access-value-01",
          "secret-key": "secret-value-01",
          delete: ["region"],
          save_token: "v1.token01",
        },
      );
    });
  });
});
