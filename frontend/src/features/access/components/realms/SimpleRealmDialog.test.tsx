import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { mockRealms, realmPath, renderRealms } from "@/test/access-realms";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

beforeEach(() => {
  vi.resetAllMocks();
  mockRealms({
    realm: "pve",
    type: "pve",
    comment: "Proxmox VE authentication server",
    tfa: "oath",
    tfa_options: { step: 40 },
    save_token: "token01",
  });
});

describe("the pve realm's Edit", () => {
  it("sends the comment and the save token only, and a TFA of none clears tfa", async () => {
    const user = await renderRealms();
    await user.click(await screen.findByRole("button", { name: "Edit pve" }));
    const comment = await screen.findByLabelText("Comment");
    await user.clear(comment);
    await user.type(comment, "Built in");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(realmPath("pve"), {
        comment: "Built in",
        save_token: "token01",
      });
    });
    await user.click(await screen.findByRole("button", { name: "Edit pve" }));
    await user.selectOptions(await screen.findByLabelText("Require TFA"), "");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenLastCalledWith(realmPath("pve"), {
        delete: ["tfa"],
        save_token: "token01",
      });
    });
    // pam and pve are never offered a Remove.
    expect(
      screen.queryByRole("button", { name: "Remove pve" }),
    ).not.toBeInTheDocument();
  });
});

describe("a realm's Remove", () => {
  it("asks for its name, and the guard's 409 asks for the override that sends force", async () => {
    mockRealms({ realm: "pve", type: "pve" }, [
      { realm: "realm01", type: "ldap" },
    ]);
    vi.mocked(apiClient.delete).mockRejectedValueOnce(
      new ApiClientError(409, {
        error: "self_credential_conflict",
        message: "This change touches the permissions of token nexara@pve!api",
      }),
    );
    const user = await renderRealms();
    await user.click(
      await screen.findByRole("button", { name: "Remove realm01" }),
    );
    const remove = screen.getByRole("button", { name: "Remove realm" });
    expect(remove).toBeDisabled();
    await user.type(screen.getByLabelText(/to confirm/), "realm01");
    await user.click(remove);
    await user.type(
      await screen.findByLabelText("Confirmation text"),
      "realm01",
    );
    await user.click(screen.getByRole("button", { name: "Remove realm" }));
    await waitFor(() => {
      expect(apiClient.delete).toHaveBeenLastCalledWith(
        expect.stringContaining(`${realmPath("realm01")}?force=true`),
      );
    });
  });
});
