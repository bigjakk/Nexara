import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { mockRealms, realmPath, renderRealms } from "@/test/access-realms";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

beforeEach(() => {
  vi.resetAllMocks();
  mockRealms({
    realm: "realm01",
    type: "ldap",
    server1: "192.0.2.10",
    base_dn: "dc=example,dc=com",
    user_attr: "uid",
    bind_dn: "cn=bind01,dc=example,dc=com",
    mode: "ldaps",
    save_token: "token01",
  });
});

async function openEdit() {
  const user = await renderRealms();
  await user.click(await screen.findByRole("button", { name: "Edit realm01" }));
  await screen.findByLabelText("Bind Password");
  return user;
}

describe("an LDAP realm's Edit", () => {
  it("a moved server needs the bind password entered again, then sends it with the change", async () => {
    const user = await openEdit();
    const server = screen.getByLabelText("Server");
    await user.clear(server);
    await user.type(server, "192.0.2.11");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(
      screen.getByText("The server moved: enter the bind password again."),
    ).toBeInTheDocument();
    await user.type(screen.getByLabelText("Bind Password"), "secret01");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(realmPath("realm01"), {
        server1: "192.0.2.11",
        password: "secret01",
        check_connection: true,
        save_token: "token01",
      });
    });
  });

  it("builds sync-defaults-options from Scope and Remove Vanished", async () => {
    const user = await openEdit();
    await user.selectOptions(screen.getByLabelText("Scope"), "users");
    await user.click(screen.getByLabelText("ACL"));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(realmPath("realm01"), {
        "sync-defaults-options": "scope=users,remove-vanished=acl",
        check_connection: true,
        save_token: "token01",
      });
    });
  });

  it("a weaker connection is confirmed, and the save goes again with the acknowledgement", async () => {
    vi.mocked(apiClient.put).mockRejectedValueOnce(
      new ApiClientError(422, {
        error: "insecure_ldap_transport_confirm_required",
        message: "This sends passwords unencrypted.",
        details: { acknowledge_field: "acknowledge_insecure_tls" },
      }),
    );
    const user = await openEdit();
    await user.selectOptions(screen.getByLabelText("Mode"), "ldap");
    await user.type(screen.getByLabelText("Bind Password"), "secret01");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await user.click(
      await screen.findByRole("button", { name: "Save anyway" }),
    );
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenLastCalledWith(
        realmPath("realm01"),
        expect.objectContaining({
          mode: "ldap",
          acknowledge_insecure_tls: true,
        }),
      );
    });
  });

  it("a realm made elsewhere with verify on plain LDAP is not asked for its password on a comment edit", async () => {
    mockRealms({
      realm: "realm01",
      type: "ldap",
      server1: "192.0.2.10",
      base_dn: "dc=example,dc=com",
      user_attr: "uid",
      bind_dn: "cn=bind01,dc=example,dc=com",
      mode: "ldap",
      verify: true,
      save_token: "token01",
    });
    const user = await openEdit();
    await user.type(screen.getByLabelText("Comment"), "note");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(realmPath("realm01"), {
        comment: "note",
        check_connection: true,
        save_token: "token01",
      });
    });
  });
});

describe("an LDAP realm's Add", () => {
  // Proxmox's Add saves a bind user without a password, to be entered later.
  it("saves a bind user without a bind password", async () => {
    const user = await renderRealms();
    await user.click(screen.getByRole("button", { name: "Add" }));
    await user.click(
      await screen.findByRole("menuitem", { name: "LDAP Server" }),
    );
    const dialog = within(await screen.findByRole("dialog"));
    await user.type(dialog.getByLabelText("Realm"), "realm03");
    await user.type(
      dialog.getByLabelText("Base Domain Name"),
      "dc=example,dc=com",
    );
    await user.type(dialog.getByLabelText("User Attribute Name"), "uid");
    await user.type(dialog.getByLabelText("Server"), "192.0.2.10");
    await user.type(
      dialog.getByLabelText("Bind User"),
      "cn=bind01,dc=example,dc=com",
    );
    await user.click(dialog.getByRole("button", { name: "Add" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        realmPath(),
        expect.objectContaining({
          realm: "realm03",
          bind_dn: "cn=bind01,dc=example,dc=com",
        }),
      );
    });
    expect(vi.mocked(apiClient.post).mock.calls[0]?.[1]).not.toHaveProperty(
      "password",
    );
  });
});
