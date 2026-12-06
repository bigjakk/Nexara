import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { mockRealms, realmPath, renderRealms } from "@/test/access-realms";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

beforeEach(() => {
  vi.resetAllMocks();
  mockRealms({
    realm: "realm02",
    type: "openid",
    "issuer-url": "https://192.0.2.50",
    "client-id": "client01",
    client_key_set: true,
    save_token: "token01",
  });
});

describe("an OpenID Connect realm's Edit", () => {
  it("an empty Client Key sends none, and a moved issuer needs it entered again", async () => {
    const user = await renderRealms();
    await user.click(
      await screen.findByRole("button", { name: "Edit realm02" }),
    );
    const comment = await screen.findByLabelText("Comment");
    await user.type(comment, "SSO");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(realmPath("realm02"), {
        comment: "SSO",
        save_token: "token01",
      });
    });

    await user.click(
      await screen.findByRole("button", { name: "Edit realm02" }),
    );
    const issuer = await screen.findByLabelText("Issuer URL");
    await user.clear(issuer);
    await user.type(issuer, "https://192.0.2.51");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(
      screen.getByText("The issuer moved: enter the client key again."),
    ).toBeInTheDocument();
    await user.type(screen.getByLabelText("Client Key"), "key01");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenLastCalledWith(realmPath("realm02"), {
        "issuer-url": "https://192.0.2.51",
        "client-key": "key01",
        save_token: "token01",
      });
    });
  });
});
